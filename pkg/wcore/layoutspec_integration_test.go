// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package wcore

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wavetermdev/waveterm/pkg/filestore"
	"github.com/wavetermdev/waveterm/pkg/wavebase"
	"github.com/wavetermdev/waveterm/pkg/waveobj"
	"github.com/wavetermdev/waveterm/pkg/wstore"
)

func setupTestStores(t *testing.T) context.Context {
	t.Helper()
	// note: not t.TempDir(), the sqlite handles stay open for the lifetime of
	// the test binary on Windows, which would make the TempDir cleanup fail
	tmpDir, err := os.MkdirTemp("", "wcore-layoutspec-test-*")
	if err != nil {
		t.Fatalf("unable to create temp dir: %v", err)
	}
	origDataHome := wavebase.DataHome_VarCache
	origConfigHome := wavebase.ConfigHome_VarCache
	origAppPath := wavebase.AppPath_VarCache
	t.Cleanup(func() {
		wavebase.DataHome_VarCache = origDataHome
		wavebase.ConfigHome_VarCache = origConfigHome
		wavebase.AppPath_VarCache = origAppPath
		os.RemoveAll(tmpDir) // best effort, the db file is still open
	})
	wavebase.DataHome_VarCache = tmpDir
	wavebase.ConfigHome_VarCache = tmpDir
	wavebase.AppPath_VarCache = tmpDir
	if err := os.MkdirAll(filepath.Join(tmpDir, "db"), 0755); err != nil {
		t.Fatalf("unable to create db dir: %v", err)
	}
	if err := filestore.InitFilestore(); err != nil {
		t.Fatalf("error initializing filestore: %v", err)
	}
	if err := wstore.InitWStore(); err != nil {
		t.Fatalf("error initializing wstore: %v", err)
	}
	ctx, cancelFn := context.WithCancel(context.Background())
	t.Cleanup(cancelFn)
	if _, err := EnsureInitialData(); err != nil {
		t.Fatalf("error ensuring initial data: %v", err)
	}
	return ctx
}

// TestApplyWorkspaceSpecEndToEnd exercises the real store: a workspace is
// re-created from a declarative spec, then captured again and compared.
func TestApplyWorkspaceSpecEndToEnd(t *testing.T) {
	ctx := setupTestStores(t)

	client, err := wstore.DBGetSingleton[*waveobj.Client](ctx)
	if err != nil {
		t.Fatalf("unable to get client: %v", err)
	}
	if len(client.WindowIds) != 1 {
		t.Fatalf("expected 1 window, got %d", len(client.WindowIds))
	}
	window, err := wstore.DBMustGet[*waveobj.Window](ctx, client.WindowIds[0])
	if err != nil {
		t.Fatalf("unable to get window: %v", err)
	}

	spec := &waveobj.WorkspaceSpec{
		Name: "test",
		Tabs: []*waveobj.TabSpec{
			{
				Name: "dev",
				Layout: &waveobj.LayoutSpecNode{
					Type: LayoutSpecType_Row,
					Children: []*waveobj.LayoutSpecNode{
						{
							Type:     LayoutSpecType_Column,
							Children: []*waveobj.LayoutSpecNode{leafSpec("term"), leafSpec("term")},
						},
						leafSpec("term"),
					},
				},
			},
		},
	}

	applyCtx := waveobj.ContextWithUpdates(ctx)
	if err := ApplyWorkspaceSpec(applyCtx, window.WorkspaceId, spec); err != nil {
		t.Fatalf("ApplyWorkspaceSpec failed: %v", err)
	}

	ws, err := GetWorkspace(ctx, window.WorkspaceId)
	if err != nil {
		t.Fatalf("unable to read workspace: %v", err)
	}
	if len(ws.TabIds) != 1 {
		t.Fatalf("expected 1 tab, got %d", len(ws.TabIds))
	}
	tab, err := wstore.DBMustGet[*waveobj.Tab](ctx, ws.TabIds[0])
	if err != nil {
		t.Fatalf("unable to read tab: %v", err)
	}
	if tab.Name != "dev" {
		t.Fatalf("expected tab name dev, got %q", tab.Name)
	}
	if len(tab.BlockIds) != 3 {
		t.Fatalf("expected 3 blocks in tab, got %d", len(tab.BlockIds))
	}

	// the layout object must contain the new tree
	layoutState, err := wstore.DBMustGet[*waveobj.LayoutState](ctx, tab.LayoutState)
	if err != nil {
		t.Fatalf("unable to read layout state: %v", err)
	}
	rootMap, ok := layoutState.RootNode.(map[string]any)
	if !ok {
		t.Fatalf("expected layout rootnode to be a map, got %T", layoutState.RootNode)
	}
	if rootMap["flexDirection"] != LayoutSpecType_Row {
		t.Fatalf("expected root flexDirection row, got %v", rootMap["flexDirection"])
	}

	// and a settree action must be queued for a live frontend
	if layoutState.PendingBackendActions == nil || len(*layoutState.PendingBackendActions) == 0 {
		t.Fatalf("expected a pending backend action to be queued")
	}
	foundSetTree := false
	for _, action := range *layoutState.PendingBackendActions {
		if action.ActionType == LayoutActionDataType_SetTree {
			foundSetTree = true
		}
	}
	if !foundSetTree {
		t.Fatalf("expected a settree action, got %+v", *layoutState.PendingBackendActions)
	}

	// capture the live workspace again and verify the shape survived
	captured, err := CaptureWorkspaceSpec(ctx, window.WorkspaceId)
	if err != nil {
		t.Fatalf("CaptureWorkspaceSpec failed: %v", err)
	}
	if len(captured.Tabs) != 1 || captured.Tabs[0].Layout == nil {
		t.Fatalf("captured workspace has no layout: %+v", captured)
	}
	root := captured.Tabs[0].Layout
	if root.Type != LayoutSpecType_Row || len(root.Children) != 2 {
		t.Fatalf("captured root mismatch: type=%q children=%d", root.Type, len(root.Children))
	}
	left := root.Children[0]
	if left.Type != LayoutSpecType_Column || len(left.Children) != 2 {
		t.Fatalf("captured left column mismatch: type=%q children=%d", left.Type, len(left.Children))
	}
	for _, leaf := range append(left.Children, root.Children[1]) {
		if leaf.Type != LayoutSpecType_Leaf {
			t.Fatalf("expected a leaf, got %q", leaf.Type)
		}
		if leaf.Block == nil || leaf.Block.Meta.GetString(waveobj.MetaKey_View, "") != "term" {
			t.Fatalf("captured leaf does not carry the block meta: %+v", leaf)
		}
		if leaf.BlockId == "" {
			t.Fatalf("captured leaf has no blockid")
		}
	}

	// re-applying the captured spec must be stable (same shape, 3 new blocks)
	if err := ApplyWorkspaceSpec(waveobj.ContextWithUpdates(ctx), window.WorkspaceId, captured); err != nil {
		t.Fatalf("re-applying captured spec failed: %v", err)
	}
	ws2, err := GetWorkspace(ctx, window.WorkspaceId)
	if err != nil {
		t.Fatalf("unable to read workspace after re-apply: %v", err)
	}
	tab2, err := wstore.DBMustGet[*waveobj.Tab](ctx, ws2.TabIds[0])
	if err != nil {
		t.Fatalf("unable to read tab after re-apply: %v", err)
	}
	if len(tab2.BlockIds) != 3 {
		t.Fatalf("expected 3 blocks after re-apply, got %d", len(tab2.BlockIds))
	}
}
