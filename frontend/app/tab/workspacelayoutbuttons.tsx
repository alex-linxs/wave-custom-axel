// Copyright 2026, Command Line Inc.
// SPDX-License-Identifier: Apache-2.0

import { Tooltip } from "@/app/element/tooltip";
import { TabRpcClient } from "@/app/store/wshrpcutil";
import { useWaveEnv, WaveEnv, WaveEnvSubset } from "@/app/waveenv/waveenv";
import { fireAndForget, makeIconClass } from "@/util/util";
import { memo, useCallback, useEffect, useRef, useState } from "react";

export type WorkspaceLayoutButtonsEnv = WaveEnvSubset<{
    electron: {
        confirmBox: WaveEnv["electron"]["confirmBox"];
    };
    rpc: {
        WorkspaceSaveSnapshotCommand: WaveEnv["rpc"]["WorkspaceSaveSnapshotCommand"];
        WorkspaceApplySnapshotCommand: WaveEnv["rpc"]["WorkspaceApplySnapshotCommand"];
    };
}>;

// workspace meta key holding the layout saved with the "save workspace layout" button
// (mirrors wcore.MetaKey_LayoutSnapshot on the backend)
const LayoutSnapshotMetaKey = "layout:snapshot";
const FlashDurationMs = 1800;

type FlashTarget = "save" | "reload";
type FlashKind = "saved" | "error";
type FlashState = { target: FlashTarget; kind: FlashKind } | null;

const ButtonClass =
    "flex h-[22px] px-2 justify-end mb-1 items-center rounded-md mr-1 box-border cursor-pointer bg-hover hover:bg-hoverbg transition-colors text-[12px]";
const ButtonIdleClass = "text-secondary";
const ButtonOkClass = "text-accent";
const ButtonErrorClass = "text-error";
const ButtonDisabledClass = "text-secondary opacity-40";

function formatSavedAt(savedAt: number): string {
    if (!savedAt) {
        return "";
    }
    try {
        return new Date(savedAt).toLocaleString();
    } catch {
        return "";
    }
}

// WorkspaceLayoutButtons are the two buttons next to the workspace switcher:
//  - save: stores the current layout (tabs, split tree, block meta: commands, cwd, urls)
//  - reload: rebuilds the workspace from that saved layout
// The same saved layout is restored automatically whenever the workspace is reopened, no
// matter how its window was closed.
const WorkspaceLayoutButtons = memo(({ workspace }: { workspace: Workspace }) => {
    const env = useWaveEnv<WorkspaceLayoutButtonsEnv>();
    const [flash, setFlash] = useState<FlashState>(null);
    const flashTimerRef = useRef<number>(null);

    useEffect(() => {
        return () => window.clearTimeout(flashTimerRef.current);
    }, []);

    const showFlash = useCallback((target: FlashTarget, kind: FlashKind) => {
        window.clearTimeout(flashTimerRef.current);
        setFlash({ target, kind });
        flashTimerRef.current = window.setTimeout(() => setFlash(null), FlashDurationMs);
    }, []);

    const snapshot = (workspace?.meta?.[LayoutSnapshotMetaKey] ?? null) as { savedat?: number } | null;
    const hasSnapshot = snapshot != null;
    const savedAt = snapshot?.savedat ?? 0;
    const savedAtText = formatSavedAt(savedAt);
    const workspaceId = workspace?.oid;
    const workspaceName = workspace?.name || "untitled workspace";

    const onSave = useCallback(() => {
        if (!workspaceId) {
            return;
        }
        fireAndForget(async () => {
            try {
                await env.rpc.WorkspaceSaveSnapshotCommand(TabRpcClient, { workspaceid: workspaceId });
                showFlash("save", "saved");
            } catch (e) {
                console.error("error saving workspace layout", e);
                showFlash("save", "error");
            }
        });
    }, [env, workspaceId, showFlash]);

    const onReload = useCallback(() => {
        if (!workspaceId) {
            return;
        }
        fireAndForget(async () => {
            if (!hasSnapshot) {
                showFlash("reload", "error");
                return;
            }
            const ok = await env.electron.confirmBox({
                title: "Reload workspace layout",
                message: `Reload "${workspaceName}" from its saved layout?`,
                detail: `Every tab and block is rebuilt from the layout saved at ${savedAtText}. Commands running in this workspace are stopped and started again.`,
                okLabel: "Reload",
                cancelLabel: "Cancel",
            });
            if (!ok) {
                return;
            }
            try {
                await env.rpc.WorkspaceApplySnapshotCommand(TabRpcClient, { workspaceid: workspaceId });
                showFlash("reload", "saved");
            } catch (e) {
                console.error("error reloading workspace layout", e);
                showFlash("reload", "error");
            }
        });
    }, [env, workspaceId, workspaceName, hasSnapshot, savedAtText, showFlash]);

    if (workspace == null) {
        return null;
    }

    const saveFlash = flash?.target === "save" ? flash.kind : null;
    const reloadFlash = flash?.target === "reload" ? flash.kind : null;

    const saveIcon = saveFlash === "saved" ? "check" : saveFlash === "error" ? "triangle-exclamation" : "floppy-disk";
    const reloadIcon =
        reloadFlash === "saved" ? "check" : reloadFlash === "error" ? "triangle-exclamation" : "arrows-rotate";

    const saveColorClass = saveFlash === "saved" ? ButtonOkClass : saveFlash === "error" ? ButtonErrorClass : ButtonIdleClass;
    const reloadColorClass = !hasSnapshot
        ? ButtonDisabledClass
        : reloadFlash === "saved"
          ? ButtonOkClass
          : reloadFlash === "error"
            ? ButtonErrorClass
            : ButtonIdleClass;

    const saveTooltip = hasSnapshot && savedAtText ? `Save workspace layout (last saved ${savedAtText})` : "Save workspace layout";
    const reloadTooltip = hasSnapshot
        ? `Reload the saved workspace layout${savedAtText ? ` (saved ${savedAtText})` : ""}`
        : "Reload saved workspace layout (nothing saved yet)";

    return (
        <>
            <Tooltip
                content={saveTooltip}
                placement="bottom"
                divClassName={`${ButtonClass} ${saveColorClass}`}
                divStyle={{ WebkitAppRegion: "no-drag" } as React.CSSProperties}
                divOnClick={onSave}
            >
                <i className={makeIconClass(saveIcon, true)} />
            </Tooltip>
            <Tooltip
                content={reloadTooltip}
                placement="bottom"
                divClassName={`${ButtonClass} ${reloadColorClass}`}
                divStyle={{ WebkitAppRegion: "no-drag" } as React.CSSProperties}
                divOnClick={onReload}
            >
                <i className={makeIconClass(reloadIcon, true)} />
            </Tooltip>
        </>
    );
});

WorkspaceLayoutButtons.displayName = "WorkspaceLayoutButtons";

export { WorkspaceLayoutButtons };