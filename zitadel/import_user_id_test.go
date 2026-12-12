package zitadel

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// TestImportRecordsIDAttribute imports the documented ID of every resource whose own ID is also an
// optional and ForceNew attribute, then plans the imported state against a configuration that pins
// that ID. The attribute has to hold the imported ID: a configuration that pins it would otherwise
// be compared against an empty attribute and plan a replacement of the user.
func TestImportRecordsIDAttribute(t *testing.T) {
	const userID = "123456789012345678"
	tests := []struct {
		resource string
		importID string
	}{
		{
			resource: "zitadel_human_user",
			importID: userID + ":123456789012345678:Password1!",
		},
		{
			resource: "zitadel_machine_user",
			importID: userID + ":true:123456789012345678:my-machine-user:my-client-secret",
		},
	}
	for _, tt := range tests {
		res := Provider().ResourcesMap[tt.resource]
		if res == nil {
			t.Fatalf("%s is not a registered resource", tt.resource)
		}
		t.Run(tt.resource+"/records the id", func(t *testing.T) {
			data := importedState(t, res, tt.importID)
			if got := data.Get("user_id").(string); got != userID {
				t.Errorf("user_id after import = %q, want %q", got, userID)
			}
		})
		t.Run(tt.resource+"/keeps a pinned id", func(t *testing.T) {
			data := importedState(t, res, tt.importID)
			diff, err := res.Diff(context.Background(), data.State(), terraform.NewResourceConfigRaw(map[string]interface{}{"user_id": userID}), nil)
			if err != nil {
				t.Fatalf("Diff() error = %v", err)
			}
			if attr := diff.Attributes["user_id"]; attr != nil && attr.RequiresNew {
				t.Errorf("planning a pinned user_id replaces the user: old=%q new=%q", attr.Old, attr.New)
			}
		})
		t.Run(tt.resource+"/keeps a generated id", func(t *testing.T) {
			data := importedState(t, res, tt.importID)
			diff, err := res.Diff(context.Background(), data.State(), terraform.NewResourceConfigRaw(map[string]interface{}{}), nil)
			if err != nil {
				t.Fatalf("Diff() error = %v", err)
			}
			if attr := diff.Attributes["user_id"]; attr != nil && attr.RequiresNew {
				t.Errorf("planning without a user_id replaces the user: old=%q new=%q", attr.Old, attr.New)
			}
		})
	}
}

// importedState returns the state that the resources importer produces for the given import ID.
func importedState(t *testing.T, res *schema.Resource, importID string) *schema.ResourceData {
	t.Helper()
	data := res.TestResourceData()
	data.SetId(importID)
	if _, err := res.Importer.StateContext(context.Background(), data, nil); err != nil {
		t.Fatalf("importing %q failed: %v", importID, err)
	}
	return data
}
