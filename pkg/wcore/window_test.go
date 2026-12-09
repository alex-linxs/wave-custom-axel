// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package wcore

import (
	"testing"

	"github.com/wavetermdev/waveterm/pkg/waveobj"
	"github.com/wavetermdev/waveterm/pkg/wstore"
)

func workspaceListHas(list waveobj.WorkspaceList, workspaceId string) bool {
	for _, entry := range list {
		if entry.WorkspaceId == workspaceId {
			return true
		}
	}
	return false
}

// TestWorkspacesSurviveWindowClose is the regression test for "closing all windows of a
// workspace deletes the workspace". Closing a window (or its last tab) must never delete the
// workspace; only an explicit DeleteWorkspace may.
func TestWorkspacesSurviveWindowClose(t *testing.T) {
	ctx := setupTestStores(t)

	// an unsaved (unnamed) workspace, like the one a plain "New Window" gets
	ws, err := CreateWorkspace(ctx, "", "", "", false, false)
	if err != nil {
		t.Fatalf("error creating workspace: %v", err)
	}
	win, err := CreateWindow(ctx, nil, ws.OID)
	if err != nil {
		t.Fatalf("error creating window: %v", err)
	}

	t.Run("closing the last tab closes the window but keeps the workspace", func(t *testing.T) {
		if _, err := DeleteTab(ctx, ws.OID, ws.TabIds[0], false); err != nil {
			t.Fatalf("error deleting tab: %v", err)
		}
		if err := CloseWindow(ctx, win.OID, true); err != nil {
			t.Fatalf("error closing window: %v", err)
		}
		if _, err := GetWorkspace(ctx, ws.OID); err != nil {
			t.Fatalf("workspace was deleted together with its window: %v", err)
		}
		client, err := wstore.DBGetSingleton[*waveobj.Client](ctx)
		if err != nil {
			t.Fatalf("error getting client: %v", err)
		}
		for _, windowId := range client.WindowIds {
			if windowId == win.OID {
				t.Fatalf("window %s is still in client.windowids", win.OID)
			}
		}
		ownerWindowId, _ := wstore.DBFindWindowForWorkspaceId(ctx, ws.OID)
		if ownerWindowId != "" {
			t.Fatalf("workspace %s still claims window %s", ws.OID, ownerWindowId)
		}
	})

	t.Run("the kept workspace is saved and shows up in the workspace list", func(t *testing.T) {
		saved, err := GetWorkspace(ctx, ws.OID)
		if err != nil {
			t.Fatalf("error getting workspace: %v", err)
		}
		if saved.Name == "" || saved.Icon == "" || saved.Color == "" {
			t.Fatalf("workspace is still unsaved (name=%q icon=%q color=%q), it would be invisible in the switcher",
				saved.Name, saved.Icon, saved.Color)
		}
		list, err := ListWorkspaces(ctx)
		if err != nil {
			t.Fatalf("error listing workspaces: %v", err)
		}
		if !workspaceListHas(list, ws.OID) {
			t.Fatalf("workspace %s is missing from ListWorkspaces", ws.OID)
		}
	})

	t.Run("reopening the empty workspace gives it a fresh tab", func(t *testing.T) {
		newWin, err := CreateWindow(ctx, nil, ws.OID)
		if err != nil {
			t.Fatalf("error re-creating window: %v", err)
		}
		reopened, err := GetWorkspace(ctx, ws.OID)
		if err != nil {
			t.Fatalf("error getting workspace: %v", err)
		}
		if len(reopened.TabIds) != 1 {
			t.Fatalf("expected 1 tab after reopening, got %d", len(reopened.TabIds))
		}
		if reopened.ActiveTabId != reopened.TabIds[0] {
			t.Fatalf("expected the new tab to be active, got %q", reopened.ActiveTabId)
		}
		if err := CloseWindow(ctx, newWin.OID, true); err != nil {
			t.Fatalf("error closing window: %v", err)
		}
	})

	t.Run("explicit delete still removes the workspace", func(t *testing.T) {
		deleted, _, err := DeleteWorkspace(ctx, ws.OID, true)
		if err != nil {
			t.Fatalf("error deleting workspace: %v", err)
		}
		if !deleted {
			t.Fatalf("expected the workspace to be deleted")
		}
		if _, err := GetWorkspace(ctx, ws.OID); err == nil {
			t.Fatalf("workspace %s still exists after DeleteWorkspace", ws.OID)
		}
		list, err := ListWorkspaces(ctx)
		if err != nil {
			t.Fatalf("error listing workspaces: %v", err)
		}
		if workspaceListHas(list, ws.OID) {
			t.Fatalf("workspace %s is still listed after DeleteWorkspace", ws.OID)
		}
	})
}