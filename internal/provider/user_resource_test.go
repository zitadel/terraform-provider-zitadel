package provider

import (
	"encoding/json"
	"testing"
)

func TestMergePatch(t *testing.T) {
	tests := []struct {
		name, from, to, want string
	}{
		{"unchanged", `{"a":1,"b":{"c":"x"}}`, `{"b":{"c":"x"},"a":1.0}`, `{}`},
		{"changed member", `{"a":1}`, `{"a":2}`, `{"a":2}`},
		{"removed member", `{"a":1,"b":2}`, `{"a":1}`, `{"b":null}`},
		{"removed nested member", `{"address":{"city":"Bern","zip":"3000"}}`, `{"address":{"city":"Bern"}}`, `{"address":{"zip":null}}`},
		{"object replaced by a scalar", `{"a":{"b":1}}`, `{"a":"x"}`, `{"a":"x"}`},
		{"scalar replaced by an object", `{"a":"x"}`, `{"a":{"b":1}}`, `{"a":{"b":1}}`},
		{"arrays replaced whole", `{"a":[1,2]}`, `{"a":[1]}`, `{"a":[1]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var from, to map[string]any
			if err := json.Unmarshal([]byte(tt.from), &from); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.to), &to); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(mergePatch(from, to))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("mergePatch(%s, %s) = %s, want %s", tt.from, tt.to, got, tt.want)
			}
		})
	}
}

func TestSameBuiltinSchema(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"https://nextgen.com/api/schemas/human-user", "https://zitadel.com/schemas/v1/human-user", true},
		{"https://zitadel.com/schemas/v1/human-user", "https://id.example.com/schemas/human-user", true},
		{"https://zitadel.com/schemas/v1/human-user", "https://zitadel.com/schemas/v1/machine-user", false},
		{"rev_01", "rev_01", true},
		{"rev_01", "rev_02", false},
	}
	for _, tt := range tests {
		if got := sameBuiltinSchema(tt.a, tt.b); got != tt.want {
			t.Errorf("sameBuiltinSchema(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}
