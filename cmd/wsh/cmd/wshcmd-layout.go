// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/wavetermdev/waveterm/pkg/waveobj"
	"github.com/wavetermdev/waveterm/pkg/wshrpc"
	"github.com/wavetermdev/waveterm/pkg/wshrpc/wshclient"
)

// layout presets: declarative layout trees (row/column/leaf) that can be saved
// from a live workspace and re-applied later. A preset can be bound to a
// workspace ("wsh layout use <name>"), in which case it is re-applied whenever
// the app/window opens (all blocks are destroyed and re-created).

const layoutPresetsFileName = "layout-presets.json" // must match wcore.PresetsFileName

var layoutCmd = &cobra.Command{
	Use:   "layout",
	Short: "save/apply declarative layout presets",
	Long: `Save and apply declarative layout presets.

A preset describes the whole workspace: every tab, and for each tab a layout
tree whose nodes are "row" (side by side), "column" (stacked) or "leaf" (a
block). This makes split directions explicit, which the normal "wsh run/view"
commands cannot express.

Examples:
  wsh layout dump                      # print the current tab layout as JSON
  wsh layout dump -w                   # print the whole workspace as JSON
  wsh layout save dev                  # snapshot the workspace as preset "dev"
  wsh layout use dev                   # apply preset "dev" now, and on every open
  wsh layout apply dev                 # apply preset "dev" now (no binding)
  wsh layout apply my-layout.json      # apply a hand-written layout file
  wsh layout apply my-layout.json -t   # apply only to the current tab
  wsh layout list                      # list presets + the bound preset
  wsh layout off                       # stop re-applying a preset on open
  wsh layout rm dev                    # delete preset "dev"`,
}

var layoutDumpWorkspace bool
var layoutApplyTabOnly bool
var layoutUseDefault bool
var layoutOffDefault bool

var layoutDumpCmd = &cobra.Command{
	Use:     "dump",
	Short:   "print the current tab (or workspace) layout as JSON",
	Args:    cobra.NoArgs,
	RunE:    layoutDumpRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutSaveCmd = &cobra.Command{
	Use:     "save NAME",
	Short:   "save the current workspace (all tabs + layouts) as a preset",
	Args:    cobra.ExactArgs(1),
	RunE:    layoutSaveRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutUseCmd = &cobra.Command{
	Use:     "use NAME",
	Short:   "apply a preset now and re-apply it every time the window opens",
	Args:    cobra.ExactArgs(1),
	RunE:    layoutUseRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutApplyCmd = &cobra.Command{
	Use:     "apply NAME|FILE",
	Short:   "apply a preset or a layout JSON file to the workspace (destructive)",
	Args:    cobra.ExactArgs(1),
	RunE:    layoutApplyRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutOffCmd = &cobra.Command{
	Use:     "off",
	Short:   "remove the preset binding (stop re-applying layouts on open)",
	Args:    cobra.NoArgs,
	RunE:    layoutOffRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "list saved presets and the bound preset",
	Args:    cobra.NoArgs,
	RunE:    layoutListRun,
	PreRunE: preRunSetupRpcClient,
}

var layoutRmCmd = &cobra.Command{
	Use:     "rm NAME",
	Short:   "delete a saved preset",
	Args:    cobra.ExactArgs(1),
	RunE:    layoutRmRun,
	PreRunE: preRunSetupRpcClient,
}

func init() {
	rootCmd.AddCommand(layoutCmd)
	layoutCmd.AddCommand(layoutDumpCmd)
	layoutCmd.AddCommand(layoutSaveCmd)
	layoutCmd.AddCommand(layoutUseCmd)
	layoutCmd.AddCommand(layoutApplyCmd)
	layoutCmd.AddCommand(layoutOffCmd)
	layoutCmd.AddCommand(layoutListCmd)
	layoutCmd.AddCommand(layoutRmCmd)

	layoutDumpCmd.Flags().BoolVarP(&layoutDumpWorkspace, "workspace", "w", false, "dump the whole workspace instead of the current tab")
	layoutApplyCmd.Flags().BoolVarP(&layoutApplyTabOnly, "tab", "t", false, "apply only to the current tab (uses the first tab of the preset/file)")
	layoutUseCmd.Flags().BoolVar(&layoutUseDefault, "default", false, "make this the client-wide default preset (used by workspaces without their own binding)")
	layoutOffCmd.Flags().BoolVar(&layoutOffDefault, "default", false, "remove the client-wide default preset instead of the workspace binding")
}

func currentWorkspaceId() (string, error) {
	wsId := os.Getenv("WAVETERM_WORKSPACEID")
	if wsId == "" {
		return "", fmt.Errorf("WAVETERM_WORKSPACEID is not set (run this from a Wave terminal block)")
	}
	return wsId, nil
}

func layoutPresetsPath() string {
	info, err := wshclient.WaveInfoCommand(RpcClient, &wshrpc.RpcOpts{Timeout: 2000})
	if err != nil || info == nil || info.ConfigDir == "" {
		return layoutPresetsFileName
	}
	return filepath.Join(info.ConfigDir, layoutPresetsFileName)
}

func writeJSONOutput(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("error encoding json: %w", err)
	}
	WriteStdout("%s\n", string(data))
	return nil
}

func layoutDumpRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:dump", rtnErr == nil)
	}()
	if layoutDumpWorkspace {
		wsId, err := currentWorkspaceId()
		if err != nil {
			return err
		}
		spec, err := wshclient.WorkspaceCaptureCommand(RpcClient, wsId, &wshrpc.RpcOpts{Timeout: 5000})
		if err != nil {
			return fmt.Errorf("error capturing workspace: %w", err)
		}
		return writeJSONOutput(spec)
	}
	tabId := getTabIdFromEnv()
	if tabId == "" {
		return fmt.Errorf("no WAVETERM_TABID env var set")
	}
	spec, err := wshclient.LayoutCaptureCommand(RpcClient, tabId, &wshrpc.RpcOpts{Timeout: 5000})
	if err != nil {
		return fmt.Errorf("error capturing tab layout: %w", err)
	}
	return writeJSONOutput(spec)
}

func layoutSaveRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:save", rtnErr == nil)
	}()
	wsId, err := currentWorkspaceId()
	if err != nil {
		return err
	}
	name := args[0]
	spec, err := wshclient.WorkspaceSavePresetCommand(RpcClient, wshrpc.CommandWorkspaceSavePresetData{
		WorkspaceId: wsId,
		Name:        name,
	}, &wshrpc.RpcOpts{Timeout: 10000})
	if err != nil {
		return fmt.Errorf("error saving preset: %w", err)
	}
	WriteStdout("saved preset %q (%d tab(s)) to %s\n", name, len(spec.Tabs), layoutPresetsPath())
	return nil
}

func bindWorkspacePreset(wsId string, name string) error {
	oref := waveobj.MakeORef(waveobj.OType_Workspace, wsId)
	err := wshclient.SetMetaCommand(RpcClient, wshrpc.CommandSetMetaData{
		ORef: oref,
		Meta: waveobj.MetaMapType{"layout:preset": name},
	}, &wshrpc.RpcOpts{Timeout: 3000})
	if err != nil {
		return fmt.Errorf("error binding preset to workspace: %w", err)
	}
	return nil
}

func bindClientPreset(name string) error {
	clientId := os.Getenv("WAVETERM_CLIENTID")
	if clientId == "" {
		return fmt.Errorf("WAVETERM_CLIENTID is not set (run this from a Wave terminal block)")
	}
	err := wshclient.SetMetaCommand(RpcClient, wshrpc.CommandSetMetaData{
		ORef: waveobj.MakeORef(waveobj.OType_Client, clientId),
		Meta: waveobj.MetaMapType{"layout:preset": name},
	}, &wshrpc.RpcOpts{Timeout: 3000})
	if err != nil {
		return fmt.Errorf("error binding default preset: %w", err)
	}
	return nil
}

func getClientPreset() string {
	clientId := os.Getenv("WAVETERM_CLIENTID")
	if clientId == "" {
		return ""
	}
	meta, err := wshclient.GetMetaCommand(RpcClient, wshrpc.CommandGetMetaData{
		ORef: waveobj.MakeORef(waveobj.OType_Client, clientId),
	}, &wshrpc.RpcOpts{Timeout: 3000})
	if err != nil || meta == nil {
		return ""
	}
	name, _ := meta["layout:preset"].(string)
	return name
}

func layoutUseRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:use", rtnErr == nil)
	}()
	wsId, err := currentWorkspaceId()
	if err != nil {
		return err
	}
	name := args[0]
	tabCount, err := wshclient.WorkspaceApplyCommand(RpcClient, wshrpc.CommandWorkspaceApplyData{
		WorkspaceId: wsId,
		PresetName:  name,
	}, &wshrpc.RpcOpts{Timeout: 30000})
	if err != nil {
		return fmt.Errorf("error applying preset: %w", err)
	}
	if err := bindWorkspacePreset(wsId, name); err != nil {
		return err
	}
	if layoutUseDefault {
		if err := bindClientPreset(name); err != nil {
			return err
		}
	}
	WriteStdout("applied preset %q (%d tab(s)) and bound it to this workspace; it will be re-applied on every open\n", name, tabCount)
	if layoutUseDefault {
		WriteStdout("also set as the client-wide default preset (applies to workspaces without their own binding)\n")
	}
	return nil
}

func layoutOffRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:off", rtnErr == nil)
	}()
	if layoutOffDefault {
		if err := bindClientPreset(""); err != nil {
			return err
		}
		WriteStdout("client-wide default preset removed\n")
		return nil
	}
	wsId, err := currentWorkspaceId()
	if err != nil {
		return err
	}
	if err := bindWorkspacePreset(wsId, ""); err != nil {
		return err
	}
	WriteStdout("preset binding removed; the workspace will now open with its live layout\n")
	return nil
}

func layoutListRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:list", rtnErr == nil)
	}()
	names, err := wshclient.PresetListCommand(RpcClient, &wshrpc.RpcOpts{Timeout: 3000})
	if err != nil {
		return fmt.Errorf("error listing presets: %w", err)
	}
	bound := ""
	if wsId, wsErr := currentWorkspaceId(); wsErr == nil {
		meta, metaErr := wshclient.GetMetaCommand(RpcClient, wshrpc.CommandGetMetaData{
			ORef: waveobj.MakeORef(waveobj.OType_Workspace, wsId),
		}, &wshrpc.RpcOpts{Timeout: 3000})
		if metaErr == nil && meta != nil {
			bound, _ = meta["layout:preset"].(string)
		}
	}
	defaultPreset := getClientPreset()
	if len(names) == 0 {
		WriteStdout("no presets saved yet (use `wsh layout save <name>`)\n")
	} else {
		WriteStdout("presets (%s):\n", layoutPresetsPath())
		for _, name := range names {
			marker := " "
			if name == bound {
				marker = "*"
			}
			WriteStdout("  %s %s\n", marker, name)
		}
	}
	if bound != "" {
		WriteStdout("\nbound to this workspace: %s (re-applied on every open)\n", bound)
	} else {
		WriteStdout("\nno preset bound to this workspace\n")
	}
	if defaultPreset != "" {
		WriteStdout("client-wide default preset: %s\n", defaultPreset)
	}
	return nil
}

func layoutRmRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:rm", rtnErr == nil)
	}()
	name := args[0]
	if err := wshclient.PresetDeleteCommand(RpcClient, name, &wshrpc.RpcOpts{Timeout: 3000}); err != nil {
		return fmt.Errorf("error deleting preset: %w", err)
	}
	WriteStdout("deleted preset %q\n", name)
	return nil
}

// parseLayoutFile reads a JSON file that may contain a WorkspaceSpec, a
// TabSpec, or a bare LayoutSpecNode.
func parseLayoutFile(path string) (wsSpec *waveobj.WorkspaceSpec, nodeSpec *waveobj.LayoutSpecNode, tabSpec *waveobj.TabSpec, rtnErr error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error reading %s: %w", path, err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, nil, nil, fmt.Errorf("error parsing %s: %w", path, err)
	}
	if _, ok := probe["tabs"]; ok {
		var spec waveobj.WorkspaceSpec
		if err := json.Unmarshal(data, &spec); err != nil {
			return nil, nil, nil, fmt.Errorf("error parsing workspace spec: %w", err)
		}
		return &spec, nil, nil, nil
	}
	if _, ok := probe["layout"]; ok {
		var spec waveobj.TabSpec
		if err := json.Unmarshal(data, &spec); err != nil {
			return nil, nil, nil, fmt.Errorf("error parsing tab spec: %w", err)
		}
		return nil, nil, &spec, nil
	}
	if _, ok := probe["type"]; ok {
		var spec waveobj.LayoutSpecNode
		if err := json.Unmarshal(data, &spec); err != nil {
			return nil, nil, nil, fmt.Errorf("error parsing layout node: %w", err)
		}
		return nil, &spec, nil, nil
	}
	return nil, nil, nil, fmt.Errorf("%s does not look like a layout file (expected \"tabs\", \"layout\" or \"type\" at the top level)", path)
}

func layoutApplyRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("layout:apply", rtnErr == nil)
	}()
	arg := args[0]

	var wsSpec *waveobj.WorkspaceSpec
	var nodeSpec *waveobj.LayoutSpecNode
	fileInfo, statErr := os.Stat(arg)
	if statErr == nil && !fileInfo.IsDir() {
		var tabSpec *waveobj.TabSpec
		wsSpec, nodeSpec, tabSpec, rtnErr = parseLayoutFile(arg)
		if rtnErr != nil {
			return rtnErr
		}
		if tabSpec != nil {
			wsSpec = &waveobj.WorkspaceSpec{Tabs: []*waveobj.TabSpec{tabSpec}}
		}
	} else {
		preset, err := wshclient.PresetGetCommand(RpcClient, arg, &wshrpc.RpcOpts{Timeout: 5000})
		if err != nil {
			return fmt.Errorf("error reading preset %q (also not a readable file): %w", arg, err)
		}
		wsSpec = preset
	}

	if layoutApplyTabOnly {
		tabId := getTabIdFromEnv()
		if tabId == "" {
			return fmt.Errorf("no WAVETERM_TABID env var set")
		}
		layoutNode := nodeSpec
		if layoutNode == nil {
			if wsSpec == nil || len(wsSpec.Tabs) == 0 || wsSpec.Tabs[0].Layout == nil {
				return fmt.Errorf("layout source does not contain a tab layout")
			}
			layoutNode = wsSpec.Tabs[0].Layout
		}
		blockCount, err := wshclient.LayoutApplyCommand(RpcClient, wshrpc.CommandLayoutApplyData{
			TabId: tabId,
			Spec:  layoutNode,
		}, &wshrpc.RpcOpts{Timeout: 30000})
		if err != nil {
			return fmt.Errorf("error applying layout to tab: %w", err)
		}
		WriteStdout("applied layout to current tab (%d block(s) created)\n", blockCount)
		return nil
	}

	if nodeSpec != nil {
		// a bare layout node applies to the current tab
		tabId := getTabIdFromEnv()
		if tabId == "" {
			return fmt.Errorf("no WAVETERM_TABID env var set")
		}
		blockCount, err := wshclient.LayoutApplyCommand(RpcClient, wshrpc.CommandLayoutApplyData{
			TabId: tabId,
			Spec:  nodeSpec,
		}, &wshrpc.RpcOpts{Timeout: 30000})
		if err != nil {
			return fmt.Errorf("error applying layout to tab: %w", err)
		}
		WriteStdout("applied layout to current tab (%d block(s) created)\n", blockCount)
		return nil
	}

	wsId, err := currentWorkspaceId()
	if err != nil {
		return err
	}
	tabCount, err := wshclient.WorkspaceApplyCommand(RpcClient, wshrpc.CommandWorkspaceApplyData{
		WorkspaceId: wsId,
		Spec:        wsSpec,
	}, &wshrpc.RpcOpts{Timeout: 30000})
	if err != nil {
		return fmt.Errorf("error applying workspace layout: %w", err)
	}
	WriteStdout("applied workspace layout (%d tab(s))\n", tabCount)
	return nil
}
