package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"go.zitadel.com/zitadel/v5/api"
)

func TestTokenIsPersonal(t *testing.T) {
	user, err := (&api.User{
		ID:         "user_1",
		Schema:     "default",
		Attributes: api.UserAttributes{},
		Metadata:   api.UserMetadata{Status: api.UserMetadataStatusActive},
		Teams:      []api.UserTeam{},
	}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name         string
		token        string
		status       int
		body         string
		wantPersonal bool
		wantErr      bool
		wantCalls    int32
	}{
		{name: "a person's token", token: "t", status: http.StatusOK, body: string(user), wantPersonal: true, wantCalls: 1},
		{
			name:  "a person's token without user.read",
			token: "t", status: http.StatusForbidden,
			body:         `{"code":"auth.scope_insufficient","message":"The token was not issued with the scope user.read."}`,
			wantPersonal: true, wantCalls: 1,
		},
		{
			name:  "a project secret",
			token: "t", status: http.StatusUnauthorized,
			body:      `{"code":"auth.unauthenticated","message":"no session"}`,
			wantCalls: 1,
		},
		{
			name:  "a server that cannot tell",
			token: "t", status: http.StatusServiceUnavailable,
			body:    `{"code":"svc.unavailable","message":"try again"}`,
			wantErr: true, wantCalls: 1,
		},
		{name: "no token", wantCalls: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != api.PathPrefix+"/users/me" {
					t.Errorf("request to %s, want %s/users/me", r.URL.Path, api.PathPrefix)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			client, err := api.New(server.URL, bearerToken(tt.token))
			if err != nil {
				t.Fatal(err)
			}
			data := &providerData{client: client, hasToken: tt.token != ""}

			// Asked twice: the API is asked only once.
			for range 2 {
				personal, err := data.tokenIsPersonal(context.Background())
				if (err != nil) != tt.wantErr {
					t.Fatalf("tokenIsPersonal() error = %v, want error %t", err, tt.wantErr)
				}
				if personal != tt.wantPersonal {
					t.Errorf("tokenIsPersonal() = %t, want %t", personal, tt.wantPersonal)
				}
			}
			wantCalls := tt.wantCalls
			if tt.wantErr {
				// A failure is not cached: the next call asks again.
				wantCalls = 2
			}
			if got := calls.Load(); got != wantCalls {
				t.Errorf("the API was asked %d times, want %d", got, wantCalls)
			}
		})
	}
}
