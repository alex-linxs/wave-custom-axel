// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package wcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/wavetermdev/waveterm/pkg/wavebase"
	"github.com/wavetermdev/waveterm/pkg/waveobj"
	"github.com/wavetermdev/waveterm/pkg/wstore"
)

// Layout spec support:
//
// A layout spec is a declarative tree of LayoutSpecNode values. Unlike the
// index-path based PortableLayout, it states the flex direction of every
// container explicitly, so "two blocks stacked, then a third on the right"
// can be expressed exactly:
//
//	row
//	├── column
//	│   ├── leaf (block 1)
//	│   └── leaf (block 2)
//	└── leaf (block 3)
//
// Presets are stored on disk (config dir) and can be bound to a workspace via
// the workspace meta key "layout:preset". When a workspace is bound, the preset
// is re-applied every time the app/window opens (blocks are destroyed and
// re-created, so nothing survives from the previous session unless saved).

const (
	LayoutSpecType_Row    = "row"
	LayoutSpecType_Column = "column"
	LayoutSpecType_Leaf   = "leaf"

	// workspace meta key holding the name of the bound preset
	MetaKey_LayoutPreset = "layout:preset"

	// workspace meta key holding the layout snapshot saved with the "save workspace layout"
	// button. The snapshot is re-applied whenever the workspace gets a new window, so tabs,
	// block layouts, terminal commands and web pages come back as they were saved.
	MetaKey_LayoutSnapshot = "layout:snapshot"

	DefaultLayoutNodeSize = 10
	PresetsFileName       = "layout-presets.json"
)

// layoutSnapshotRecord is the value stored under MetaKey_LayoutSnapshot.
type layoutSnapshotRecord struct {
	SavedAt int64                  `json:"savedat"` // unix milli
	Spec    *waveobj.WorkspaceSpec `json:"spec"`
}

func GetLayoutPresetsPath() string {
	return filepath.Join(wavebase.GetWaveConfigDir(), PresetsFileName)
}

// ResolveWorkspaceForTabId returns the id of the workspace that contains tabId.
func ResolveWorkspaceForTabId(ctx context.Context, tabId string) (string, error) {
	wsId, err := wstore.DBFindWorkspaceForTabId(ctx, tabId)
	if err != nil {
		return "", fmt.Errorf("error finding workspace for tab %s: %w", tabId, err)
	}
	if wsId == "" {
		return "", fmt.Errorf("no workspace found for tab %s", tabId)
	}
	return wsId, nil
}

// ---------------------------------------------------------------------------
// capture
// ---------------------------------------------------------------------------

func CaptureTabSpec(ctx context.Context, tabId string) (*waveobj.TabSpec, error) {
	tab, err := wstore.DBMustGet[*waveobj.Tab](ctx, tabId)
	if err != nil {
		return nil, fmt.Errorf("tab %s not found: %w", tabId, err)
	}
	layoutState, err := wstore.DBMustGet[*waveobj.LayoutState](ctx, tab.LayoutState)
	if err != nil {
		return nil, fmt.Errorf("layout state for tab %s not found: %w", tabId, err)
	}
	spec := &waveobj.TabSpec{TabId: tab.OID, Name: tab.Name}
	if layoutState.RootNode == nil {
		return spec, nil
	}
	root, err := captureLayoutNode(ctx, layoutState.RootNode)
	if err != nil {
		return nil, err
	}
	spec.Layout = root
	return spec, nil
}

func captureLayoutNode(ctx context.Context, raw any) (*waveobj.LayoutSpecNode, error) {
	nodeMap, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid layout node (expected object)")
	}
	spec := &waveobj.LayoutSpecNode{}
	if size, ok := nodeMap["size"].(float64); ok && size > 0 {
		uintSize := uint(size)
		spec.Size = &uintSize
	}
	if children, ok := nodeMap["children"].([]any); ok && len(children) > 0 {
		flexDir, _ := nodeMap["flexDirection"].(string)
		spec.Type = LayoutSpecType_Row
		if flexDir == "column" {
			spec.Type = LayoutSpecType_Column
		}
		for _, child := range children {
			childSpec, err := captureLayoutNode(ctx, child)
			if err != nil {
				return nil, err
			}
			spec.Children = append(spec.Children, childSpec)
		}
		return spec, nil
	}
	dataMap, _ := nodeMap["data"].(map[string]any)
	blockId, _ := dataMap["blockId"].(string)
	if blockId == "" {
		return nil, fmt.Errorf("layout leaf node without blockid")
	}
	block, err := wstore.DBGet[*waveobj.Block](ctx, blockId)
	if err != nil {
		return nil, fmt.Errorf("error reading block %s: %w", blockId, err)
	}
	if block == nil {
		return nil, fmt.Errorf("layout references unknown block %s", blockId)
	}
	spec.Type = LayoutSpecType_Leaf
	spec.BlockId = block.OID
	spec.Block = &waveobj.BlockDef{Meta: copyBlockMeta(block.Meta)}
	return spec, nil
}

func copyBlockMeta(meta waveobj.MetaMapType) waveobj.MetaMapType {
	rtn := make(waveobj.MetaMapType, len(meta))
	for key, val := range meta {
		rtn[key] = val
	}
	return rtn
}

func CaptureWorkspaceSpec(ctx context.Context, workspaceId string) (*waveobj.WorkspaceSpec, error) {
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return nil, err
	}
	spec := &waveobj.WorkspaceSpec{Name: ws.Name, Tabs: make([]*waveobj.TabSpec, 0, len(ws.TabIds))}
	for _, tabId := range ws.TabIds {
		tabSpec, err := CaptureTabSpec(ctx, tabId)
		if err != nil {
			return nil, fmt.Errorf("error capturing tab %s: %w", tabId, err)
		}
		spec.Tabs = append(spec.Tabs, tabSpec)
	}
	return spec, nil
}

// ---------------------------------------------------------------------------
// apply
// ---------------------------------------------------------------------------

// ApplySpecToTab destroys every block currently in the tab, re-creates the
// blocks described by the spec, and installs the resulting layout tree.
// It returns the number of blocks that were created.
func ApplySpecToTab(ctx context.Context, tabId string, spec *waveobj.LayoutSpecNode) (int, error) {
	if spec == nil {
		return 0, fmt.Errorf("empty layout spec")
	}
	tab, err := wstore.DBMustGet[*waveobj.Tab](ctx, tabId)
	if err != nil {
		return 0, fmt.Errorf("tab %s not found: %w", tabId, err)
	}
	existingBlockIds := append([]string{}, tab.BlockIds...)
	for _, blockId := range existingBlockIds {
		if err := DeleteBlock(ctx, blockId, false); err != nil {
			log.Printf("layoutspec: error deleting block %s: %v\n", blockId, err)
		}
	}
	blockCount := 0
	createBlockFn := func(createCtx context.Context, blockDef *waveobj.BlockDef) (string, error) {
		block, err := CreateBlock(createCtx, tabId, blockDef, nil)
		if err != nil {
			return "", err
		}
		return block.OID, nil
	}
	rootNode, err := buildNodeFromSpec(ctx, createBlockFn, spec, &blockCount)
	if err != nil {
		return blockCount, err
	}
	if blockCount == 0 {
		return 0, fmt.Errorf("layout spec does not contain any blocks")
	}
	if err := writeLayoutTree(ctx, tabId, rootNode); err != nil {
		return blockCount, err
	}
	return blockCount, nil
}

// buildBlockFn creates a block from a block definition and returns its block id.
// It is a function type (rather than a direct call to CreateBlock) so the tree
// building logic can be unit tested without a database.
type buildBlockFn func(ctx context.Context, blockDef *waveobj.BlockDef) (string, error)

func buildNodeFromSpec(ctx context.Context, createBlock buildBlockFn, spec *waveobj.LayoutSpecNode, blockCount *int) (any, error) {
	if spec == nil {
		return nil, fmt.Errorf("nil layout node in spec")
	}
	size := DefaultLayoutNodeSize
	if spec.Size != nil && *spec.Size > 0 {
		size = int(*spec.Size)
	}
	nodeType := spec.Type
	if nodeType == "" {
		if len(spec.Children) > 0 {
			nodeType = LayoutSpecType_Row
		} else {
			nodeType = LayoutSpecType_Leaf
		}
	}
	switch nodeType {
	case LayoutSpecType_Leaf:
		if spec.Block == nil {
			return nil, fmt.Errorf("leaf layout node is missing a block definition")
		}
		if spec.Block.Meta == nil || spec.Block.Meta.GetString(waveobj.MetaKey_View, "") == "" {
			return nil, fmt.Errorf("leaf layout node block is missing view metadata")
		}
		blockId, err := createBlock(ctx, spec.Block)
		if err != nil {
			return nil, fmt.Errorf("error creating block for layout spec: %w", err)
		}
		*blockCount++
		return map[string]any{
			"id":            uuid.NewString(),
			"flexDirection": LayoutSpecType_Row,
			"size":          size,
			"data":          map[string]any{"blockId": blockId},
		}, nil
	case LayoutSpecType_Row, LayoutSpecType_Column:
		if len(spec.Children) == 0 {
			return nil, fmt.Errorf("%s layout node has no children", nodeType)
		}
		children := make([]any, 0, len(spec.Children))
		for _, childSpec := range spec.Children {
			childNode, err := buildNodeFromSpec(ctx, createBlock, childSpec, blockCount)
			if err != nil {
				return nil, err
			}
			children = append(children, childNode)
		}
		return map[string]any{
			"id":            uuid.NewString(),
			"flexDirection": nodeType,
			"size":          size,
			"children":      children,
		}, nil
	default:
		return nil, fmt.Errorf("unknown layout node type %q (expected row, column or leaf)", nodeType)
	}
}

func writeLayoutTree(ctx context.Context, tabId string, rootNode any) error {
	layoutId, err := GetLayoutIdForTab(ctx, tabId)
	if err != nil {
		return err
	}
	layoutState, err := wstore.DBMustGet[*waveobj.LayoutState](ctx, layoutId)
	if err != nil {
		return fmt.Errorf("error reading layout state %s: %w", layoutId, err)
	}
	layoutState.RootNode = rootNode
	layoutState.MagnifiedNodeId = ""
	layoutState.FocusedNodeId = ""
	layoutState.LeafOrder = nil
	layoutState.PendingBackendActions = nil
	if err := wstore.DBUpdate(ctx, layoutState); err != nil {
		return fmt.Errorf("error writing layout tree: %w", err)
	}
	// a live frontend keeps the tree in memory, so also queue a settree action
	return QueueLayoutActionForTab(ctx, tabId, waveobj.LayoutActionData{
		ActionType: LayoutActionDataType_SetTree,
		RootNode:   rootNode,
		Focused:    true,
	})
}

// ApplyWorkspaceSpec re-creates the workspace so that it matches the spec:
// extra tabs are deleted, missing tabs are created, and every tab's blocks are
// destroyed and re-created from the spec.
func ApplyWorkspaceSpec(ctx context.Context, workspaceId string, spec *waveobj.WorkspaceSpec) error {
	if spec == nil || len(spec.Tabs) == 0 {
		return fmt.Errorf("workspace spec has no tabs")
	}
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return err
	}
	for len(ws.TabIds) > len(spec.Tabs) {
		lastTabId := ws.TabIds[len(ws.TabIds)-1]
		if _, err := DeleteTab(ctx, workspaceId, lastTabId, false); err != nil {
			return fmt.Errorf("error deleting extra tab %s: %w", lastTabId, err)
		}
		ws, err = GetWorkspace(ctx, workspaceId)
		if err != nil {
			return err
		}
	}
	for idx, tabSpec := range spec.Tabs {
		var tabId string
		if idx < len(ws.TabIds) {
			tabId = ws.TabIds[idx]
			if tabSpec.Name != "" {
				if err := wstore.UpdateTabName(ctx, tabId, tabSpec.Name); err != nil {
					log.Printf("layoutspec: error renaming tab %s: %v\n", tabId, err)
				}
			}
		} else {
			tabId, err = CreateTab(ctx, workspaceId, tabSpec.Name, false, true)
			if err != nil {
				return fmt.Errorf("error creating tab %d: %w", idx, err)
			}
		}
		if tabSpec.Layout == nil {
			continue
		}
		if _, err := ApplySpecToTab(ctx, tabId, tabSpec.Layout); err != nil {
			return fmt.Errorf("error applying layout to tab %s: %w", tabId, err)
		}
	}
	ws, err = GetWorkspace(ctx, workspaceId)
	if err != nil {
		return err
	}
	if len(ws.TabIds) > 0 {
		if err := SetActiveTab(ctx, workspaceId, ws.TabIds[0]); err != nil {
			return fmt.Errorf("error setting active tab: %w", err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// presets
// ---------------------------------------------------------------------------

func LoadPresets() (map[string]*waveobj.WorkspaceSpec, error) {
	presets := make(map[string]*waveobj.WorkspaceSpec)
	path := GetLayoutPresetsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return presets, nil
		}
		return nil, fmt.Errorf("error reading %s: %w", path, err)
	}
	if len(data) == 0 {
		return presets, nil
	}
	if err := json.Unmarshal(data, &presets); err != nil {
		return nil, fmt.Errorf("error parsing %s: %w", path, err)
	}
	return presets, nil
}

func SavePresets(presets map[string]*waveobj.WorkspaceSpec) error {
	data, err := json.MarshalIndent(presets, "", "  ")
	if err != nil {
		return fmt.Errorf("error encoding presets: %w", err)
	}
	path := GetLayoutPresetsPath()
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return fmt.Errorf("error writing %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("error renaming preset file: %w", err)
	}
	return nil
}

func SaveWorkspacePreset(ctx context.Context, workspaceId string, name string) (*waveobj.WorkspaceSpec, error) {
	if name == "" {
		return nil, fmt.Errorf("preset name is required")
	}
	spec, err := CaptureWorkspaceSpec(ctx, workspaceId)
	if err != nil {
		return nil, err
	}
	presets, err := LoadPresets()
	if err != nil {
		return nil, err
	}
	presets[name] = spec
	if err := SavePresets(presets); err != nil {
		return nil, err
	}
	return spec, nil
}

func DeletePreset(name string) error {
	presets, err := LoadPresets()
	if err != nil {
		return err
	}
	if _, ok := presets[name]; !ok {
		return fmt.Errorf("preset %q not found", name)
	}
	delete(presets, name)
	return SavePresets(presets)
}

func GetPreset(name string) (*waveobj.WorkspaceSpec, error) {
	presets, err := LoadPresets()
	if err != nil {
		return nil, err
	}
	spec, ok := presets[name]
	if !ok {
		return nil, fmt.Errorf("preset %q not found (looked in %s)", name, GetLayoutPresetsPath())
	}
	return spec, nil
}

// ApplyPresetToWorkspace applies a named preset to the workspace (destructive).
func ApplyPresetToWorkspace(ctx context.Context, workspaceId string, name string) error {
	spec, err := GetPreset(name)
	if err != nil {
		return err
	}
	return ApplyWorkspaceSpec(ctx, workspaceId, spec)
}

// SetWorkspaceBoundPreset stores (or clears, when name is empty) the preset
// name that should be re-applied whenever the workspace/window is opened.
func SetWorkspaceBoundPreset(ctx context.Context, workspaceId string, name string) error {
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return err
	}
	wsMeta := ws.Meta
	if wsMeta == nil {
		wsMeta = make(waveobj.MetaMapType)
	}
	if name == "" {
		delete(wsMeta, MetaKey_LayoutPreset)
	} else {
		wsMeta[MetaKey_LayoutPreset] = name
	}
	ws.Meta = wsMeta
	return wstore.DBUpdate(ctx, ws)
}

func GetWorkspaceBoundPreset(workspaceId string) (string, error) {
	ctx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelFn()
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return "", err
	}
	if ws.Meta == nil {
		return "", nil
	}
	name, _ := ws.Meta[MetaKey_LayoutPreset].(string)
	return name, nil
}

// GetClientBoundPreset returns the client-wide default preset (stored on the
// client object), used for workspaces that have no binding of their own.
func GetClientBoundPreset(ctx context.Context) (string, error) {
	client, err := wstore.DBGetSingleton[*waveobj.Client](ctx)
	if err != nil {
		return "", err
	}
	if client.Meta == nil {
		return "", nil
	}
	name, _ := client.Meta[MetaKey_LayoutPreset].(string)
	return name, nil
}

// ---------------------------------------------------------------------------
// workspace layout snapshots ("save workspace layout" button)
// ---------------------------------------------------------------------------

// SaveWorkspaceSnapshot captures the workspace (tabs, layout trees, block meta) and stores
// it on the workspace itself. The snapshot is what "reload" re-applies and what is restored
// whenever the workspace is reopened, so it must survive window closes, tab closes and app
// restarts. Returns the captured spec and its save time (unix milli).
func SaveWorkspaceSnapshot(ctx context.Context, workspaceId string) (*waveobj.WorkspaceSpec, int64, error) {
	spec, err := CaptureWorkspaceSpec(ctx, workspaceId)
	if err != nil {
		return nil, 0, err
	}
	if spec == nil || len(spec.Tabs) == 0 {
		return nil, 0, fmt.Errorf("workspace %s has no tabs to save", workspaceId)
	}
	rec := layoutSnapshotRecord{SavedAt: time.Now().UnixMilli(), Spec: spec}
	// round-trip through JSON so the meta value is plain JSON (it is read back as map[string]any)
	rawRec, err := json.Marshal(rec)
	if err != nil {
		return nil, 0, fmt.Errorf("error encoding workspace snapshot: %w", err)
	}
	var metaVal any
	if err := json.Unmarshal(rawRec, &metaVal); err != nil {
		return nil, 0, fmt.Errorf("error decoding workspace snapshot: %w", err)
	}
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return nil, 0, err
	}
	wsMeta := ws.Meta
	if wsMeta == nil {
		wsMeta = make(waveobj.MetaMapType)
	}
	wsMeta[MetaKey_LayoutSnapshot] = metaVal
	ws.Meta = wsMeta
	if err := wstore.DBUpdate(ctx, ws); err != nil {
		return nil, 0, fmt.Errorf("error storing workspace snapshot: %w", err)
	}
	log.Printf("layoutspec: saved layout of workspace %s (%d tabs)\n", workspaceId, len(spec.Tabs))
	return spec, rec.SavedAt, nil
}

// GetWorkspaceSnapshot returns the saved layout of a workspace, or (nil, 0, nil) when the
// workspace was never saved.
func GetWorkspaceSnapshot(ctx context.Context, workspaceId string) (*waveobj.WorkspaceSpec, int64, error) {
	ws, err := GetWorkspace(ctx, workspaceId)
	if err != nil {
		return nil, 0, err
	}
	if ws.Meta == nil {
		return nil, 0, nil
	}
	raw, ok := ws.Meta[MetaKey_LayoutSnapshot]
	if !ok || raw == nil {
		return nil, 0, nil
	}
	rawRec, err := json.Marshal(raw)
	if err != nil {
		return nil, 0, fmt.Errorf("error encoding workspace snapshot of %s: %w", workspaceId, err)
	}
	var rec layoutSnapshotRecord
	if err := json.Unmarshal(rawRec, &rec); err != nil {
		return nil, 0, fmt.Errorf("error decoding workspace snapshot of %s: %w", workspaceId, err)
	}
	if rec.Spec == nil || len(rec.Spec.Tabs) == 0 {
		return nil, 0, nil
	}
	return rec.Spec, rec.SavedAt, nil
}

// ApplyWorkspaceSnapshot re-creates the workspace from its saved layout: every tab/block is
// destroyed and rebuilt from the snapshot, so terminal commands run again and web pages
// navigate again. It is an error to apply a workspace that was never saved.
func ApplyWorkspaceSnapshot(ctx context.Context, workspaceId string) (*waveobj.WorkspaceSpec, int64, error) {
	spec, savedAt, err := GetWorkspaceSnapshot(ctx, workspaceId)
	if err != nil {
		return nil, 0, err
	}
	if spec == nil {
		return nil, 0, fmt.Errorf("workspace %s has no saved layout yet (click \"Save workspace layout\" first)", workspaceId)
	}
	if err := ApplyWorkspaceSpec(ctx, workspaceId, spec); err != nil {
		return nil, 0, err
	}
	log.Printf("layoutspec: reloaded workspace %s from its saved layout\n", workspaceId)
	return spec, savedAt, nil
}

// ApplyWorkspaceSnapshotIfAny applies the saved layout when the workspace has one. Used when
// a workspace gets a new window: reopening it always shows the layout it was last saved with.
func ApplyWorkspaceSnapshotIfAny(ctx context.Context, workspaceId string) (bool, error) {
	applied, _, err := applyWorkspaceSnapshotIfAny(ctx, workspaceId)
	return applied, err
}

func applyWorkspaceSnapshotIfAny(ctx context.Context, workspaceId string) (bool, int64, error) {
	spec, savedAt, err := GetWorkspaceSnapshot(ctx, workspaceId)
	if err != nil || spec == nil {
		return false, 0, err
	}
	if err := ApplyWorkspaceSpec(ctx, workspaceId, spec); err != nil {
		return false, savedAt, err
	}
	log.Printf("layoutspec: restored saved layout of workspace %s\n", workspaceId)
	return true, savedAt, nil
}

// CountSpecTabsAndBlocks returns the tab count and the number of blocks (layout leaves) in a
// workspace spec. Used for UI feedback after save/reload.
func CountSpecTabsAndBlocks(spec *waveobj.WorkspaceSpec) (int, int) {
	if spec == nil {
		return 0, 0
	}
	tabs := len(spec.Tabs)
	blocks := 0
	var countNode func(node *waveobj.LayoutSpecNode)
	countNode = func(node *waveobj.LayoutSpecNode) {
		if node == nil {
			return
		}
		if len(node.Children) == 0 {
			if node.Block != nil {
				blocks++
			}
			return
		}
		for _, child := range node.Children {
			countNode(child)
		}
	}
	for _, tabSpec := range spec.Tabs {
		countNode(tabSpec.Layout)
	}
	return tabs, blocks
}

// ApplySavedLayoutsOnStartup restores every workspace that has a saved layout snapshot, and
// falls back to the bound preset (client default) for workspaces without a snapshot. It is
// meant to run at backend startup, before any frontend is connected, so the restored state
// is what the window shows when it appears.
func ApplySavedLayoutsOnStartup(ctx context.Context) {
	client, err := wstore.DBGetSingleton[*waveobj.Client](ctx)
	if err != nil {
		log.Printf("layoutspec: unable to read client for startup layouts: %v\n", err)
		return
	}
	defaultPreset, err := GetClientBoundPreset(ctx)
	if err != nil {
		defaultPreset = ""
	}
	for _, windowId := range client.WindowIds {
		window, err := wstore.DBGet[*waveobj.Window](ctx, windowId)
		if err != nil || window == nil {
			continue
		}
		applyCtx := waveobj.ContextWithUpdates(ctx)
		applied, _, err := applyWorkspaceSnapshotIfAny(applyCtx, window.WorkspaceId)
		if err != nil {
			log.Printf("layoutspec: error restoring saved layout of workspace %s: %v\n", window.WorkspaceId, err)
		}
		if applied {
			continue
		}
		presetName := ""
		if bound, err := GetWorkspaceBoundPreset(window.WorkspaceId); err != nil {
			log.Printf("layoutspec: unable to read workspace binding for %s: %v\n", window.WorkspaceId, err)
		} else {
			presetName = bound
		}
		if presetName == "" {
			presetName = defaultPreset
		}
		if presetName == "" {
			continue
		}
		log.Printf("layoutspec: applying preset %q to workspace %s\n", presetName, window.WorkspaceId)
		if err := ApplyPresetToWorkspace(applyCtx, window.WorkspaceId, presetName); err != nil {
			log.Printf("layoutspec: error applying preset %q: %v\n", presetName, err)
		}
	}
}
