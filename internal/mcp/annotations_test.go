package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

// wantHints is the expected annotation table: tool name -> {readOnly, destructive}.
var wantHints = map[string][2]bool{
	"ping":                     {true, false},
	"drive_search":             {true, false},
	"drive_folder_list":        {true, false},
	"drive_file_info":          {true, false},
	"drive_download_url":       {true, false},
	"drive_export_url":         {true, false},
	"drive_activity_changes":   {true, false},
	"drive_activity_deleted":   {true, false},
	"drive_activity_history":   {true, false},
	"drive_file_revisions":     {true, false},
	"drive_permissions_list":   {true, false},
	"drive_read_content":       {true, false},
	"drive_list_recent":        {true, false},
	"drive_download_content":   {true, false},
	"drive_rename":             {false, false},
	"drive_move":               {false, false},
	"drive_copy":               {false, false},
	"drive_folder_create":      {false, false},
	"drive_create_upload_url":  {false, false},
	"drive_delete":             {false, true},
	"drive_permissions_update": {false, true},
}

func TestToolAnnotations(t *testing.T) {
	srv := setupToolTest(t)

	msg := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	resp := srv.mcpServer.HandleMessage(context.Background(), msg)
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnly    *bool `json:"readOnlyHint"`
					Destructive *bool `json:"destructiveHint"`
					Idempotent  *bool `json:"idempotentHint"`
					OpenWorld   *bool `json:"openWorldHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, raw)
	}

	seen := map[string]bool{}
	for _, tool := range out.Result.Tools {
		seen[tool.Name] = true
		want, ok := wantHints[tool.Name]
		if !ok {
			t.Errorf("tool %q has no expected annotation entry; add it to wantHints", tool.Name)
			continue
		}
		a := tool.Annotations
		if a.ReadOnly == nil || a.Destructive == nil || a.Idempotent == nil || a.OpenWorld == nil {
			t.Errorf("tool %q: every hint must be set explicitly: %+v", tool.Name, a)
			continue
		}
		if *a.ReadOnly != want[0] {
			t.Errorf("tool %q: readOnlyHint=%v, want %v", tool.Name, *a.ReadOnly, want[0])
		}
		if *a.Destructive != want[1] {
			t.Errorf("tool %q: destructiveHint=%v, want %v", tool.Name, *a.Destructive, want[1])
		}
	}
	for name := range wantHints {
		if !seen[name] {
			t.Errorf("expected tool %q not listed", name)
		}
	}
	if len(out.Result.Tools) != len(wantHints) {
		t.Errorf("listed %d tools, want %d", len(out.Result.Tools), len(wantHints))
	}
}
