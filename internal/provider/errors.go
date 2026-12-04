package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
)

// apiError is an error the Zitadel API answered with: its HTTP status and the
// `{ code, message, details }` body every error response carries.
type apiError struct {
	Status  int
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details"`
}

func (e *apiError) Error() string {
	var b strings.Builder
	if e.Status != 0 {
		fmt.Fprintf(&b, "HTTP %d", e.Status)
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if len(e.Details) > 0 && string(e.Details) != "null" {
		fmt.Fprintf(&b, " (details: %s)", e.Details)
	}
	return strings.TrimSpace(b.String())
}

// statusBySuffix maps the suffix ogen gives the type of a documented error
// response to its HTTP status: getProject answers a 404 as
// *api.GetProjectNotFound.
var statusBySuffix = []struct {
	suffix string
	status int
}{
	{"BadRequest", http.StatusBadRequest},
	{"Unauthorized", http.StatusUnauthorized},
	{"Forbidden", http.StatusForbidden},
	{"NotFound", http.StatusNotFound},
	{"Conflict", http.StatusConflict},
	{"TooManyRequests", http.StatusTooManyRequests},
	{"InternalServerError", http.StatusInternalServerError},
}

// responseError is the error an operation's response stands for when it is
// not the success type the caller expected.
//
// ogen answers every operation with a type of its own per documented error
// status (*api.GetProjectNotFound), or with a wrapper that holds the status
// and the body (*api.GetReleaseErrorResponseStatusCode). Both encode to the
// error body the API sent, which is decoded here.
func responseError(res any) error {
	e := &apiError{}
	body := res
	v := reflect.ValueOf(res)
	if withStatus, ok := res.(interface{ GetStatusCode() int }); ok {
		e.Status = withStatus.GetStatusCode()
		if v.Kind() == reflect.Pointer {
			if f := v.Elem().FieldByName("Response"); f.IsValid() && f.CanAddr() {
				body = f.Addr().Interface()
			}
		}
	} else if v.IsValid() {
		name := reflect.Indirect(v).Type().Name()
		for _, s := range statusBySuffix {
			if strings.HasSuffix(name, s.suffix) {
				e.Status = s.status
				break
			}
		}
	}
	if m, ok := body.(json.Marshaler); ok {
		if raw, err := m.MarshalJSON(); err == nil {
			_ = json.Unmarshal(raw, e)
		}
	}
	if e.Status == 0 && e.Code == "" {
		return fmt.Errorf("unexpected response %T from the Zitadel API", res)
	}
	return e
}

// successResponse returns the response of an API call as its success type T,
// or the error the call failed with. It takes a call's results directly:
//
//	project, err := successResponse[*api.ProjectDetailResponse](client.GetProject(ctx, params))
func successResponse[T any](res any, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	if ok, isT := res.(T); isT {
		return ok, nil
	}
	return zero, responseError(res)
}

// isNotFound reports whether err is the API saying that what a request names
// does not exist, by an error code such as `user.not_found` or
// `team.team_not_found`.
//
// The API answers the same for an object the credential cannot see, so this
// alone does not prove the object was deleted: see objectGone. A request to
// no operation at all, `req.not_found`, as a wrong url gets, is not one.
func isNotFound(err error) bool {
	var e *apiError
	if !errors.As(err, &e) {
		return false
	}
	return strings.HasSuffix(e.Code, "not_found") && e.Code != "req.not_found"
}
