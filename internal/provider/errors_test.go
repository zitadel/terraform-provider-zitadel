package provider

import (
	"errors"
	"net/http"
	"testing"

	"go.zitadel.com/zitadel/v5/api"
)

func TestResponseError(t *testing.T) {
	tests := []struct {
		name         string
		res          any
		wantStatus   int
		wantCode     string
		wantNotFound bool
	}{
		{
			name:         "status named by the type",
			res:          &api.GetProjectNotFound{Code: "proj.not_found", Message: "project: not found"},
			wantStatus:   http.StatusNotFound,
			wantCode:     "proj.not_found",
			wantNotFound: true,
		},
		{
			name: "status held by a wrapper",
			res: &api.GetVariableErrorResponseStatusCode{
				StatusCode: http.StatusNotFound,
				Response: api.GetVariableErrorResponse{
					Type:        api.VarNotFoundGetVariableErrorResponse,
					VarNotFound: api.VarNotFound{Code: "var.not_found", Message: "variable: not found"},
				},
			},
			wantStatus:   http.StatusNotFound,
			wantCode:     "var.not_found",
			wantNotFound: true,
		},
		{
			// A request to no operation, as a wrong url makes, says nothing
			// about the object.
			name:       "no operation at the path",
			res:        &api.GetProjectNotFound{Code: "req.not_found", Message: "No API operation matches this path."},
			wantStatus: http.StatusNotFound,
			wantCode:   "req.not_found",
		},
		{
			name:       "an error that is not a miss",
			res:        &api.CreateTeamConflict{Code: "team.already_exists", Message: "team: already exists"},
			wantStatus: http.StatusConflict,
			wantCode:   "team.already_exists",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := responseError(tt.res)
			var apiErr *apiError
			if !errors.As(err, &apiErr) {
				t.Fatalf("responseError() = %v, want an *apiError", err)
			}
			if apiErr.Status != tt.wantStatus || apiErr.Code != tt.wantCode {
				t.Errorf("responseError() = %d %q, want %d %q", apiErr.Status, apiErr.Code, tt.wantStatus, tt.wantCode)
			}
			if got := isNotFound(err); got != tt.wantNotFound {
				t.Errorf("isNotFound() = %v, want %v", got, tt.wantNotFound)
			}
		})
	}
}

func TestSuccessResponse(t *testing.T) {
	team := &api.TeamResponse{ID: "team_1"}
	got, err := successResponse[*api.TeamResponse](team, nil)
	if err != nil || got != team {
		t.Fatalf("successResponse() = %v, %v, want the team", got, err)
	}

	_, err = successResponse[*api.TeamResponse](&api.GetTeamNotFound{Code: "team.not_found"}, nil)
	if !isNotFound(err) {
		t.Fatalf("successResponse() error = %v, want a not found error", err)
	}
}
