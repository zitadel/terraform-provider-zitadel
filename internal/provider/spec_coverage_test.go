package provider

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"
)

// The API's OpenAPI spec, which the Go client is generated from: go.mod
// replaces the client with the packages/go of a zitadel/nextgen checkout
// next to this repository, whose spec this is.
const defaultSpecPath = "../../../nextgen/apps/api/api/openapi/bundled/openapi.json"

// operationCoverage says how the provider handles the request of one API
// operation. A request field is named by its path in the body, such as
// `password_hash.params.time`, through arrays (`filter.field`); a query
// parameter as `?name`. Path parameters are left out: the client requires
// them.
type operationCoverage struct {
	// sends are the fields the provider sets. The test checks the fields of
	// a sent object too.
	sends []string
	// opaque are fields whose content users write as JSON and the provider
	// passes through, such as a release's documents; their content is not
	// checked.
	opaque []string
	// skips are the fields the provider leaves out on purpose, with why.
	skips map[string]string
}

// apiCoverage holds an entry for every operation the provider calls, by its
// operationId.
var apiCoverage = map[string]operationCoverage{
	"createProject": {
		sends: []string{"name", "seed_defaults"},
		skips: map[string]string{"origins": "zitadel_project_origin manages the origins"},
	},
	"updateProject": {
		sends: []string{
			"name", "password_hash", "password_hash.algorithm", "password_hash.params",
			"password_hash.params.time", "password_hash.params.memory", "password_hash.params.threads",
			"password_hash.params.cost", "password_hash.params.rounds", "password_hash.params.hash",
		},
	},
	"getProject": {},
	"getMyUser": {
		skips: map[string]string{"?project_id": "the provider asks whose its token is, not about a session"},
	},
	"addProjectOrigin":    {sends: []string{"pattern", "kind"}},
	"removeProjectOrigin": {sends: []string{"pattern"}},
	"setVariables":        {sends: []string{"?project_id", "?kind"}},
	"getVariable":         {sends: []string{"?project_id", "?kind"}},
	"deleteVariable":      {sends: []string{"?project_id", "?kind"}},
	"buildRelease": {
		sends: []string{"?project_id", "bundle", "message", "git_sha", "git_dirty"},
		opaque: []string{
			"bundle.schemas", "bundle.flow_definitions", "bundle.idps", "bundle.applications",
			"bundle.policies", "bundle.branding", "bundle.oauth",
		},
	},
	"getRelease": {sends: []string{"?project_id"}},
	"createDeployment": {
		sends: []string{"?project_id", "release_id", "targets", "ttl", "reason", "message"},
		skips: map[string]string{
			"content_hash":           "release_id names the release",
			"expected_deployment_id": "a deployment made outside Terraform is the one Terraform replaces",
		},
	},
	"getDeployment": {sends: []string{"?project_id"}},
	"listDeployments": {
		sends: []string{"?project_id", "?origin", "?live"},
		skips: map[string]string{
			"?release_id": "the provider asks which deployment one origin serves, whatever its release",
			"?expand":     "the deployment's release_id is enough",
			"?limit":      "the live view of one origin holds at most one deployment",
			"?page_token": "the live view of one origin holds at most one deployment",
		},
	},
	"removeProjectPreview": {sends: []string{"origin"}},
	"createUser": {
		sends:  []string{"?project_id", "schema"},
		opaque: []string{"attributes"},
		skips:  map[string]string{"?team_id": "zitadel_team_membership adds a user to a team"},
	},
	"updateUser": {
		sends:  []string{"schema"},
		opaque: []string{"attributes"},
		skips:  map[string]string{"dry_run": "an apply changes the user"},
	},
	"getUser":    {sends: []string{"?team_id"}},
	"deleteUser": {},
	"queryUsers": {
		sends: []string{"?project_id", "limit", "page_token", "filter", "filter.field", "filter.operation", "filter.value"},
		skips: map[string]string{
			"expand":  "the data source reads no embedded collection",
			"sorting": "the data source looks for one user",
		},
	},
	"createTeam": {sends: []string{"?project_id", "name"}},
	"updateTeam": {sends: []string{"name"}},
	"getTeam":    {},
	"queryTeams": {
		sends: []string{"?project_id", "filter", "filter.field", "filter.operation", "filter.value"},
		skips: map[string]string{
			"limit":      "a team name is unique in a project, so the first page holds the match",
			"page_token": "a team name is unique in a project, so the first page holds the match",
			"sorting":    "the data source looks for one team",
		},
	},
	"deactivateTeam":       {},
	"createTeamMembership": {sends: []string{"user_id"}},
	"deleteTeamMembership": {},
	"createGrant": {
		sends: []string{"?project_id", "relation", "expires_at", "user", "user.user_id", "team", "team.team_id"},
		skips: map[string]string{
			"user.identifier": "user_id names the user",
			"team.name":       "team_id names the team",
		},
	},
	"getGrant": {
		sends: []string{"?project_id"},
		skips: map[string]string{"?expand": "the resource reads the principal's ID only"},
	},
	"deleteGrant": {sends: []string{"?project_id"}},
}

// TestAPICoverage checks the provider against the API's spec: that every
// field of a request it sends is one it sets, passes through or leaves out
// on purpose, and that it sets every required one. A field the spec gains
// or drops fails the test, where the typed client would let the provider
// send a zero value, or leave a new setting unreachable.
func TestAPICoverage(t *testing.T) {
	spec := readSpec(t)

	called := clientCalls(t)
	for _, operationID := range called {
		if _, ok := apiCoverage[operationID]; !ok {
			t.Errorf("the provider calls %s, which apiCoverage has no entry for", operationID)
		}
	}
	for operationID := range apiCoverage {
		if !contains(called, operationID) {
			t.Errorf("apiCoverage has an entry for %s, which the provider does not call", operationID)
		}
	}

	for operationID, coverage := range apiCoverage {
		operation, ok := spec.operation(operationID)
		if !ok {
			t.Errorf("%s: no such operation in the spec", operationID)
			continue
		}
		handled := map[string]string{}
		for _, f := range coverage.sends {
			handled[f] = "sends"
		}
		for _, f := range coverage.opaque {
			handled[f] = "opaque"
		}
		for f := range coverage.skips {
			handled[f] = "skips"
		}

		seen := map[string]bool{}
		for _, param := range operation.Parameters {
			p := spec.resolve(param)
			if p["in"] != "query" {
				continue
			}
			name := "?" + p["name"].(string)
			seen[name] = true
			spec.checkField(t, operationID, name, p["required"] == true, handled)
		}
		if body, ok := operation.RequestBody(spec); ok {
			spec.checkObject(t, operationID, "", body, handled, seen)
		}
		for f := range handled {
			if !seen[f] {
				t.Errorf("%s: apiCoverage names %s, which the spec's request does not have", operationID, f)
			}
		}
	}
}

type openAPISpec map[string]any

func readSpec(t *testing.T) openAPISpec {
	t.Helper()
	path := os.Getenv("ZITADEL_OPENAPI_SPEC")
	if path == "" {
		path = defaultSpecPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read the API spec (set ZITADEL_OPENAPI_SPEC to its bundled openapi.json): %v", err)
	}
	var spec openAPISpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

type specOperation struct {
	Parameters  []map[string]any
	requestBody map[string]any
}

func (s openAPISpec) operation(operationID string) (specOperation, bool) {
	for _, item := range s["paths"].(map[string]any) {
		for _, op := range item.(map[string]any) {
			o, ok := op.(map[string]any)
			if !ok || o["operationId"] != operationID {
				continue
			}
			operation := specOperation{}
			if params, ok := o["parameters"].([]any); ok {
				for _, p := range params {
					operation.Parameters = append(operation.Parameters, p.(map[string]any))
				}
			}
			if body, ok := o["requestBody"].(map[string]any); ok {
				operation.requestBody = body
			}
			return operation, true
		}
	}
	return specOperation{}, false
}

// RequestBody is the schema of the operation's JSON request body.
func (o specOperation) RequestBody(s openAPISpec) (map[string]any, bool) {
	if o.requestBody == nil {
		return nil, false
	}
	content := s.resolve(o.requestBody)["content"].(map[string]any)
	media, ok := content["application/json"].(map[string]any)
	if !ok {
		return nil, false
	}
	return s.resolve(media["schema"].(map[string]any)), true
}

// resolve follows a $ref to what it names.
func (s openAPISpec) resolve(node map[string]any) map[string]any {
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		var target any = map[string]any(s)
		for _, key := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			target = target.(map[string]any)[strings.ReplaceAll(key, "~1", "/")]
		}
		node = target.(map[string]any)
	}
}

// fieldsOf is the object schema of node: its properties and the required
// ones, through allOf, a nullable oneOf or anyOf, and array items. A union
// of several schemas has no fields of its own to check.
func (s openAPISpec) fieldsOf(node map[string]any) (properties map[string]any, required []string) {
	node = s.resolve(node)
	properties = map[string]any{}
	if items, ok := node["items"].(map[string]any); ok {
		return s.fieldsOf(items)
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		variants, ok := node[key].([]any)
		if !ok {
			continue
		}
		var nonNull []map[string]any
		for _, v := range variants {
			variant := s.resolve(v.(map[string]any))
			if variant["type"] != "null" {
				nonNull = append(nonNull, variant)
			}
		}
		if len(nonNull) == 1 {
			return s.fieldsOf(nonNull[0])
		}
		return properties, nil
	}
	if parts, ok := node["allOf"].([]any); ok {
		for _, part := range parts {
			p, r := s.fieldsOf(part.(map[string]any))
			for k, v := range p {
				properties[k] = v
			}
			required = append(required, r...)
		}
	}
	if p, ok := node["properties"].(map[string]any); ok {
		for k, v := range p {
			properties[k] = v
		}
	}
	for _, r := range asSlice(node["required"]) {
		required = append(required, r.(string))
	}
	return properties, required
}

// checkObject checks the fields of the object at prefix, and the fields of
// each one the provider sends.
func (s openAPISpec) checkObject(t *testing.T, operationID, prefix string, node map[string]any, handled map[string]string, seen map[string]bool) {
	properties, required := s.fieldsOf(node)
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		seen[path] = true
		s.checkField(t, operationID, path, contains(required, name), handled)
		if handled[path] == "sends" {
			s.checkObject(t, operationID, path, properties[name].(map[string]any), handled, seen)
		}
	}
}

func (s openAPISpec) checkField(t *testing.T, operationID, path string, required bool, handled map[string]string) {
	switch handled[path] {
	case "":
		t.Errorf("%s: the spec's request has %s, which apiCoverage does not say the provider sends, passes "+
			"through or skips", operationID, path)
	case "skips":
		if required {
			t.Errorf("%s: the spec requires %s, which apiCoverage says the provider skips", operationID, path)
		}
	}
}

// clientCalls are the operations the provider's code calls on the API
// client, by their operationId: the method name with a lowercase first
// letter.
func clientCalls(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if receiver, ok := method.X.(*ast.SelectorExpr); ok && receiver.Sel.Name == "client" {
				name := []rune(method.Sel.Name)
				name[0] = unicode.ToLower(name[0])
				if !contains(calls, string(name)) {
					calls = append(calls, string(name))
				}
			}
			return true
		})
	}
	return calls
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
