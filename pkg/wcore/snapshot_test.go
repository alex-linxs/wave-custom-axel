// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package wcore

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wavetermdev/waveterm/pkg/waveobj"
)

func snapshotTestSpec(cmd string) *waveobj.WorkspaceSpec {
	return &waveobj.WorkspaceSpec{
		Name: "snap",
		Tabs: []*waveobj.TabSpec{
			{
				Name: "main",
				Layout: &waveobj.LayoutSpecNode{
					Type: LayoutSpecType_Column,
					Children: []*waveobj.LayoutSpecNode{
						{
							Type: LayoutSpecType_Leaf,
							Block: &waveobj.BlockDef{Meta: waveobj.MetaMapType{
								waveobj.MetaKey_View:       "term",
								waveobj.MetaKey_Controller: "cmd",
								waveobj.MetaKey_Cmd:        cmd,
								"cmd:runonstart":           true,
							}},
						},
						{
							Type: LayoutSpecType_Leaf,
							Block: &waveobj.BlockDef{Meta: waveobj.MetaMapType{
								waveobj.MetaKey_View: "web",
								waveobj.MetaKey_Url:  "https://example.com/",
							}},
						},
					},
				},
			},
		},
	}
}

// flattenSpec reduces a spec to comparable lines (block ids/tab ids change on every apply,
// so they must not take part in the comparison).
func flattenSpec(spec *waveobj.WorkspaceSpec) []string {
	rtn := []string{}
	if spec == nil {
		return rtn
	}
	for i, tabSpec := range spec.Tabs {
		rtn = append(rtn, fmt.Sprintf("tab[%d] name=%s", i, tabSpec.Name))
		var walk func(node *waveobj.LayoutSpecNode, depth int)
		walk = func(node *waveobj.LayoutSpecNode, depth int) {
			if node == nil {
				return
			}
			prefix := strings.Repeat("  ", depth)
			if len(node.Children) > 0 {
				rtn = append(rtn, fmt.Sprintf("%s%s size=%d", prefix, node.Type, sizeOfNode(node)))
				for _, child := range node.Children {
					walk(child, depth+1)
				}
				return
			}
			view, url, cmd := "", "", ""
			if node.Block != nil && node.Block.Meta != nil {
				view, url, cmd = node.Block.Meta.GetString(waveobj.MetaKey_View, ""),
					node.Block.Meta.GetString(waveobj.MetaKey_Url, ""),
					node.Block.Meta.GetString(waveobj.MetaKey_Cmd, "")
			}
			rtn = append(rtn, fmt.Sprintf("%sleaf view=%s url=%s cmd=%s size=%d", prefix, view, url, cmd, sizeOfNode(node)))
		}
		walk(tabSpec.Layout, 0)
	}
	return rtn
}

func sizeOfNode(node *waveobj.LayoutSpecNode) int {
	if node == nil || node.Size == nil {
		return DefaultLayoutNodeSize
	}
	return int(*node.Size)
}

func TestWorkspaceSnapshotSaveAndReload(t *testing.T) {
	ctx := setupTestStores(t)

	ws, err := CreateWorkspace(ctx, "snap", "star", "#58C142", false, false)
	if err != nil {
		t.Fatalf("error creating workspace: %v", err)
	}
	if err := ApplyWorkspaceSpec(ctx, ws.OID, snapshotTestSpec("echo saved")); err != nil {
		t.Fatalf("error applying initial layout: %v", err)
	}

	t.Run("reloading a workspace without a snapshot fails", func(t *testing.T) {
		if _, _, err := ApplyWorkspaceSnapshot(ctx, ws.OID); err == nil {
			t.Fatalf("expected an error for a workspace that was never saved")
		}
	})

	savedSpec, err := CaptureWorkspaceSpec(ctx, ws.OID)
	if err != nil {
		t.Fatalf("error capturing workspace: %v", err)
	}
	savedLines := flattenSpec(savedSpec)

	if _, savedAt, err := SaveWorkspaceSnapshot(ctx, ws.OID); err != nil {
		t.Fatalf("error saving snapshot: %v", err)
	} else if savedAt <= 0 {
		t.Fatalf("expected a save timestamp, got %d", savedAt)
	}

	t.Run("the snapshot is stored on the workspace (visible to the frontend)", func(t *testing.T) {
		got, savedAt, err := GetWorkspaceSnapshot(ctx, ws.OID)
		if err != nil {
			t.Fatalf("error reading snapshot: %v", err)
		}
		if savedAt <= 0 || got == nil {
			t.Fatalf("snapshot not found on the workspace (savedAt=%d)", savedAt)
		}
		if !reflect.DeepEqual(flattenSpec(got), savedLines) {
			t.Fatalf("snapshot differs from the captured layout:\n got: %v\nwant: %v", flattenSpec(got), savedLines)
		}
		tabs, blocks := CountSpecTabsAndBlocks(got)
		if tabs != 1 || blocks != 2 {
			t.Fatalf("expected 1 tab / 2 blocks in the snapshot, got %d / %d", tabs, blocks)
		}
	})

	// change the workspace layout after saving (as a user would by dragging/adding blocks)
	if err := ApplyWorkspaceSpec(ctx, ws.OID, snapshotTestSpec("echo changed")); err != nil {
		t.Fatalf("error changing layout: %v", err)
	}

	t.Run("reload rebuilds the saved layout with the original commands and web pages", func(t *testing.T) {
		if _, _, err := ApplyWorkspaceSnapshot(ctx, ws.OID); err != nil {
			t.Fatalf("error applying snapshot: %v", err)
		}
		reloaded, err := CaptureWorkspaceSpec(ctx, ws.OID)
		if err != nil {
			t.Fatalf("error capturing reloaded workspace: %v", err)
		}
		if got := flattenSpec(reloaded); !reflect.DeepEqual(got, savedLines) {
			t.Fatalf("reloaded layout does not match the saved one:\n got: %v\nwant: %v", got, savedLines)
		}
	})

	t.Run("explicit delete removes the snapshot with the workspace", func(t *testing.T) {
		if _, _, err := DeleteWorkspace(ctx, ws.OID, true); err != nil {
			t.Fatalf("error deleting workspace: %v", err)
		}
		if _, _, err := GetWorkspaceSnapshot(ctx, ws.OID); err == nil {
			t.Fatalf("expected an error reading the snapshot of a deleted workspace")
		}
	})
}

// TestCreateWindowRestoresSavedLayout covers the user-visible promise: no matter how the
// window was closed, reopening the workspace shows the layout it was last saved with.
func TestCreateWindowRestoresSavedLayout(t *testing.T) {
	ctx := setupTestStores(t)

	ws, err := CreateWorkspace(ctx, "reopen", "star", "#58C142", false, false)
	if err != nil {
		t.Fatalf("error creating workspace: %v", err)
	}
	win, err := CreateWindow(ctx, nil, ws.OID)
	if err != nil {
		t.Fatalf("error creating window: %v", err)
	}
	if err := ApplyWorkspaceSpec(ctx, ws.OID, snapshotTestSpec("echo saved")); err != nil {
		t.Fatalf("error applying layout: %v", err)
	}
	savedSpec, err := CaptureWorkspaceSpec(ctx, ws.OID)
	if err != nil {
		t.Fatalf("error capturing workspace: %v", err)
	}
	savedLines := flattenSpec(savedSpec)
	if _, _, err := SaveWorkspaceSnapshot(ctx, ws.OID); err != nil {
		t.Fatalf("error saving snapshot: %v", err)
	}

	// unsaved changes, then close the window
	if err := ApplyWorkspaceSpec(ctx, ws.OID, snapshotTestSpec("echo unsaved")); err != nil {
		t.Fatalf("error applying unsaved layout: %v", err)
	}
	if err := CloseWindow(ctx, win.OID, true); err != nil {
		t.Fatalf("error closing window: %v", err)
	}
	if _, err := GetWorkspace(ctx, ws.OID); err != nil {
		t.Fatalf("workspace should survive its window: %v", err)
	}

	// reopening restores the saved layout
	newWin, err := CreateWindow(ctx, nil, ws.OID)
	if err != nil {
		t.Fatalf("error reopening workspace: %v", err)
	}
	if newWin == nil {
		t.Fatalf("no window created for the workspace")
	}
	reopened, err := CaptureWorkspaceSpec(ctx, ws.OID)
	if err != nil {
		t.Fatalf("error capturing reopened workspace: %v", err)
	}
	if got := flattenSpec(reopened); !reflect.DeepEqual(got, savedLines) {
		t.Fatalf("reopened window does not show the saved layout:\n got: %v\nwant: %v", got, savedLines)
	}
}