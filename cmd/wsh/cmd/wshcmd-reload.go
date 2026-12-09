// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/wavetermdev/waveterm/pkg/wshrpc"
	"github.com/wavetermdev/waveterm/pkg/wshrpc/wshclient"
)

var reloadTabOnly bool

var reloadCmd = &cobra.Command{
	Use:   "reload [--tab]",
	Short: "restart every block process in the workspace (or just the current tab)",
	Long: `Restart block controllers in place.

This destroys and re-creates the controller of every terminal / command block
(terminal blocks, "wsh run" command blocks and tsunami blocks) in the current
workspace, keeping the layout, block ids and titles untouched. Web, preview and
sysinfo blocks have no process and are skipped.

Flags:
  -t, --tab    only reload blocks in the current tab

Examples:
  wsh reload          # restart every block process in the workspace
  wsh reload --tab    # restart only the blocks of the current tab`,
	Args:    cobra.NoArgs,
	RunE:    reloadRun,
	PreRunE: preRunSetupRpcClient,
}

func init() {
	rootCmd.AddCommand(reloadCmd)
	reloadCmd.Flags().BoolVarP(&reloadTabOnly, "tab", "t", false, "only reload blocks in the current tab")
}

func reloadRun(cmd *cobra.Command, args []string) (rtnErr error) {
	defer func() {
		sendActivity("reload", rtnErr == nil)
	}()
	tabId := getTabIdFromEnv()
	if tabId == "" {
		return fmt.Errorf("no WAVETERM_TABID env var set")
	}
	rtn, err := wshclient.ReloadBlocksCommand(RpcClient, wshrpc.CommandReloadBlocksData{
		TabId:     tabId,
		Workspace: !reloadTabOnly,
	}, &wshrpc.RpcOpts{Timeout: 60000})
	if err != nil {
		return fmt.Errorf("error reloading blocks: %w", err)
	}
	scope := "workspace"
	if reloadTabOnly {
		scope = "tab"
	}
	WriteStdout("reloaded %d block(s) in %s (skipped %d without a process, %d failed)\n",
		rtn.Reloaded, scope, rtn.Skipped, rtn.Failed)
	if rtn.Failed > 0 {
		WshExitCode = 1
	}
	return nil
}
