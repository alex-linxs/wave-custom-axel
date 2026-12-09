// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

package aiutil

import (
	"testing"

	"github.com/wavetermdev/waveterm/pkg/aiusechat/uctypes"
)

func makeApprovalTestOpts(autoApprove bool) uctypes.WaveChatOpts {
	tool := uctypes.ToolDefinition{
		Name:         "write_text_file",
		ToolLogName:  "gen:writefile",
		ToolApproval: func(any) string { return uctypes.ApprovalNeedsApproval },
	}
	opts := uctypes.WaveChatOpts{
		Tools: []uctypes.ToolDefinition{tool},
	}
	opts.Config.ToolAutoApprove = autoApprove
	return opts
}

// waveai:toolautoapprove=false keeps the "needs-approval" flow
func TestCreateToolUseDataKeepsApproval(t *testing.T) {
	data := CreateToolUseData("callid-1", "write_text_file", `{"path":"/tmp/x.txt"}`, makeApprovalTestOpts(false))
	if data.Approval != uctypes.ApprovalNeedsApproval {
		t.Fatalf("expected approval %q, got %q", uctypes.ApprovalNeedsApproval, data.Approval)
	}
	if data.IsApproved() {
		t.Fatalf("needs-approval tool must not be auto approved")
	}
}

// waveai:toolautoapprove=true rewrites "needs-approval" to "auto-approved"
func TestCreateToolUseDataAutoApprove(t *testing.T) {
	data := CreateToolUseData("callid-2", "write_text_file", `{"path":"/tmp/x.txt"}`, makeApprovalTestOpts(true))
	if data.Approval != uctypes.ApprovalAutoApproved {
		t.Fatalf("expected approval %q, got %q", uctypes.ApprovalAutoApproved, data.Approval)
	}
	if !data.IsApproved() {
		t.Fatalf("auto-approved tool must be approved")
	}
}

// tools that never ask for approval must stay untouched
func TestCreateToolUseDataAutoApproveLeavesAutoTools(t *testing.T) {
	opts := uctypes.WaveChatOpts{
		Tools: []uctypes.ToolDefinition{{Name: "web_navigate", ToolLogName: "web:navigate"}},
	}
	opts.Config.ToolAutoApprove = true
	data := CreateToolUseData("callid-3", "web_navigate", `{"url":"https://example.com"}`, opts)
	if data.Approval != "" {
		t.Fatalf("expected empty approval for auto tool, got %q", data.Approval)
	}
}