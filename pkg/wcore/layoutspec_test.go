// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package wcore

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/wavetermdev/waveterm/pkg/wavebase"
	"github.com/wavetermdev/waveterm/pkg/waveobj"
)

func leafSpec(view string) *waveobj.LayoutSpecNode {
	return &waveobj.LayoutSpecNode{
		Type: LayoutSpecType_Leaf,
		Block: &waveobj.BlockDef{
			Meta: waveobj.MetaMapType{waveobj.MetaKey_View: view},
		},
	}
}

type testLayoutNode struct {
	Id            string `json:"id"`
	FlexDirection string `json:"flexDirection"`
	Size          int    `json:"size"`
	Data          *struct {
		BlockId string `json:"blockId"`
	} `json:"data"`
	Children []*testLayoutNode `json:"children"`
}

// "two blocks stacked on the left, one on the right" must produce:
// row [ column [leaf, leaf], leaf ]
func TestBuildNodeFromSpecColumnPlusRight(t *testing.T) {
	spec := &waveobj.LayoutSpecNode{
		Type: LayoutSpecType_Row,
		Children: []*waveobj.LayoutSpecNode{
			{
				Type:     LayoutSpecType_Column,
				Children: []*waveobj.LayoutSpecNode{leafSpec("term"), leafSpec("term")},
			},
			leafSpec("web"),
		},
	}
	createCount := 0
	createBlock := func(ctx context.Context, blockDef *waveobj.BlockDef) (string, error) {
		createCount++
		return fmt.Sprintf("block-%d", createCount), nil
	}
	blockCount := 0
	raw, err := buildNodeFromSpec(context.Background(), createBlock, spec, &blockCount)
	if err != nil {
		t.Fatalf("buildNodeFromSpec failed: %v", err)
	}
	if blockCount != 3 {
		t.Fatalf("expected 3 blocks, got %d", blockCount)
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var root testLayoutNode
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if root.FlexDirection != LayoutSpecType_Row {
		t.Fatalf("root flexDirection: expected row, got %q", root.FlexDirection)
	}
	if len(root.Children) != 2 {
		t.Fatalf("expected 2 root children, got %d", len(root.Children))
	}
	left := root.Children[0]
	if left.FlexDirection != LayoutSpecType_Column {
		t.Fatalf("left child flexDirection: expected column, got %q", left.FlexDirection)
	}
	if len(left.Children) != 2 {
		t.Fatalf("expected 2 stacked children, got %d", len(left.Children))
	}
	if left.Children[0].Data == nil || left.Children[0].Data.BlockId != "block-1" {
		t.Fatalf("expected left top block to be block-1")
	}
	if left.Children[1].Data == nil || left.Children[1].Data.BlockId != "block-2" {
		t.Fatalf("expected left bottom block to be block-2")
	}
	right := root.Children[1]
	if right.Data == nil || right.Data.BlockId != "block-3" {
		t.Fatalf("expected right block to be block-3")
	}
	if right.Size != DefaultLayoutNodeSize {
		t.Fatalf("expected default size %d, got %d", DefaultLayoutNodeSize, right.Size)
	}
}

func TestBuildNodeFromSpecRejectsEmptyLeaf(t *testing.T) {
	spec := &waveobj.LayoutSpecNode{Type: LayoutSpecType_Row, Children: []*waveobj.LayoutSpecNode{leafSpec("")}}
	createBlock := func(ctx context.Context, blockDef *waveobj.BlockDef) (string, error) {
		return "block-x", nil
	}
	blockCount := 0
	if _, err := buildNodeFromSpec(context.Background(), createBlock, spec, &blockCount); err == nil {
		t.Fatalf("expected an error for a leaf without view metadata")
	}
}

func TestPresetFileRoundTrip(t *testing.T) {
	origConfigHome := wavebase.ConfigHome_VarCache
	t.Cleanup(func() {
		wavebase.ConfigHome_VarCache = origConfigHome
	})
	wavebase.ConfigHome_VarCache = t.TempDir()

	spec := &waveobj.WorkspaceSpec{
		Name: "main",
		Tabs: []*waveobj.TabSpec{
			{Name: "fs", Layout: leafSpec("term")},
		},
	}
	if err := SavePresets(map[string]*waveobj.WorkspaceSpec{"dev": spec}); err != nil {
		t.Fatalf("SavePresets failed: %v", err)
	}
	loaded, err := LoadPresets()
	if err != nil {
		t.Fatalf("LoadPresets failed: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected 1 preset, got %d", len(loaded))
	}
	got, ok := loaded["dev"]
	if !ok {
		t.Fatalf("preset dev not found")
	}
	if len(got.Tabs) != 1 || got.Tabs[0].Name != "fs" {
		t.Fatalf("preset content mismatch: %+v", got)
	}
	if err := DeletePreset("dev"); err != nil {
		t.Fatalf("DeletePreset failed: %v", err)
	}
	loaded, err = LoadPresets()
	if err != nil {
		t.Fatalf("LoadPresets after delete failed: %v", err)
	}
	if _, ok := loaded["dev"]; ok {
		t.Fatalf("preset dev should have been deleted")
	}
}
