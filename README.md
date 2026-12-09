# Wave Terminal 0.14.5 改造版（工作区常驻 / 声明式布局 / 布局快照）

> 本仓库是 [Wave Terminal](https://github.com/wavetermdev/waveterm) **v0.14.5** 的改造分支（fork），
> 在上游源码基础上按“工作区（workspace）作为一个可长期维护的对象”重新整理了几个核心行为，
> 并新增了可脚本化的布局预设、布局快照与批量重载命令。
>
> - 上游原始 README：[README.upstream.md](README.upstream.md)
> - 许可证：Apache-2.0，见 [LICENSE](LICENSE)（改造文件沿用上游版权头 `SPDX-License-Identifier: Apache-2.0`）
> - 基线上游：`v0.14.5`；仓库历史被压成一个提交，对照上游用 `git diff` 配合下方第 8 节的上游 remote 方式

---

## English summary

A personal fork of Wave Terminal v0.14.5 that adds: **workspace-per-window** semantics (switching a
workspace opens/focuses its own window; closing a window no longer deletes the workspace; the only
deletion path is an explicit "x" in the workspace switcher), **declarative layout presets**
(`wsh layout dump/save/use/apply/off/list/rm`, row/column/leaf trees with explicit split directions),
**workspace layout snapshots** with Save/Reload buttons in the tab bar (restored automatically when the
workspace is reopened), **`wsh reload [--tab]`** to restart block controllers in place, a
**`waveai:toolautoapprove`** config key, plus the new RPCs, docs and tests behind them. All changes are
relative to the upstream v0.14.5 tree at the root commit.

---

## 1. 改造动机（上游 0.14.5 的问题）

| 上游行为 | 带来的问题 |
| --- | --- |
| 切换工作区 = 在同一个窗口里替换当前工作区 | 多工作区并行使用很别扭；切走的工作区可能被顺手删掉 |
| 关闭窗口时会顺带删除其工作区（未命名/空工作区） | 关一次窗口就丢一个工作区，长期维护无从谈起 |
| 布局只能靠拖拽/点击分割，`wsh run`/`wsh view` 无法表达分割方向 | 布局不可脚本化，也无法固定下来复用 |
| 没有“保存布局 / 重载布局” | 重启后布局和命令只能靠历史记录手工恢复 |
| 重载 block 只能一个个点重启图标 | 改完代码要重复点 N 次 |
| AI 工具调用每次都要点批准 | 批量改文件时非常打断节奏 |

本改造的目标：**工作区是长期对象、布局是可声明可保存可恢复的资产、命令可批量重载**。

## 2. 这次补充了什么（改动总览）

| # | 能力 | 用户入口 | 主要文件 |
| --- | --- | --- | --- |
| 1 | 工作区常驻：一个工作区一个窗口，切换 = 打开/聚焦它的窗口 | 工作区列表、菜单 `Switch Workspace`、`Cmd/Ctrl+1..9` | `emain/emain-window.ts`、`emain/emain-menu.ts`、`emain/emain-tabview.ts`、`frontend/app/tab/workspaceswitcher.tsx` |
| 2 | 关窗/切换不再丢工作区；唯一删除入口是工作区列表里的 `x`（带确认框） | 工作区列表行尾 `x` | `pkg/wcore/window.go`、`pkg/wcore/workspace.go`、`emain/emain-window.ts` |
| 3 | 声明式布局预设 `wsh layout` | `wsh layout dump/save/use/apply/off/list/rm` | `cmd/wsh/cmd/wshcmd-layout.go`、`pkg/wcore/layoutspec.go`、`pkg/waveobj/wtype.go` |
| 4 | 布局快照：标签栏两个按钮“保存布局 / 重载布局” | 工作区名右侧 💾 / 🔄 | `frontend/app/tab/workspacelayoutbuttons.tsx`、`pkg/wcore/layoutspec.go` |
| 5 | 工作区重开时自动恢复已保存布局；空工作区自动补一个标签页 | 自动，无需操作 | `pkg/wcore/window.go`、`emain/emain-window.ts`、`cmd/server/main-server.go` |
| 6 | `wsh reload [--tab]`：原地重启 block 控制器 | `wsh reload` / `wsh reload --tab` | `cmd/wsh/cmd/wshcmd-reload.go`、`pkg/wshrpc/wshserver/wshserver.go` |
| 7 | `wsh` 在 `cmd` 类型 block 里也能解析出 tab/block（原来只有 `WAVETERM_TABID`） | 自动，cmd block 里的 `wsh layout ...` 等可直接用 | `cmd/wsh/cmd/wshcmd-root.go` |
| 8 | 新增配置 `waveai:toolautoapprove`（AI 工具调用自动批准） | `settings.json` | `pkg/wconfig/*`、`pkg/aiusechat/*`、`schema/settings.json` |
| 9 | 文档与测试 | `docs/docs/wsh-reference.mdx`、`docs/docs/config.mdx`、`pkg/wcore/*_test.go`、`pkg/aiusechat/aiutil/aiutil_test.go` | 见第 5 节 |

### 2.1 工作区常驻（workspace-per-window）

- **切换工作区不再替换当前窗口内容**，而是打开目标工作区自己的窗口；窗口已存在则聚焦它
  （`openWorkspaceInNewWindow()`，并额外扫描 `client.windowids` 找后端已归属的窗口，
  带“同一工作区并发打开”去重保护）。
- **关闭窗口不再删除工作区**：`CloseWindow()` 改为调用 `EnsureWorkspaceSaved()`，
  给未命名工作区补上“保存工作区”会有的默认 name/icon/color，并广播 `workspaceupdate`，
  保证它在工作区列表里仍然可见、可再打开。
- **唯一删除路径**：工作区列表里的 `x` → Electron `delete-workspace`（带确认对话框，显示工作区名）→
  后端 `DeleteWorkspace()` → 关闭其窗口。工作区带名字且有标签页时，非强制删除会被后端忽略。
- 工作区窗口重开（`CreateWindow`）时先应用该工作区的布局快照；若工作区没有任何标签页，
  自动创建一个，避免出现“空白窗口”。

### 2.2 声明式布局预设 `wsh layout`

数据模型（`pkg/waveobj/wtype.go`）：`LayoutSpecNode{type: row|column|leaf, size, blockid, block, children}`、
`TabSpec{tabid, name, layout}`、`WorkspaceSpec{name, tabs[]}`。
与上游基于 index 路径的 `PortableLayout` 不同，**每个容器的分割方向都是显式声明的**，
因此“左边上下两个、右边一个”可以精确表达，不再依赖插入顺序推断。

命令：

```sh
wsh layout dump [-w]              # 打印当前 tab（-w：整个工作区）的布局 JSON
wsh layout save dev               # 把当前工作区（全部 tab + 布局 + block meta）存成预设 dev
wsh layout use dev [--default]    # 立即应用并绑定到本工作区；--default 同时设为客户端默认预设
wsh layout apply dev              # 只立即应用，不绑定
wsh layout apply layout.json      # 应用手写文件（WorkspaceSpec / TabSpec / 裸 LayoutSpecNode 均可）
wsh layout apply dev -t           # 只替换当前 tab（取预设的第一个 tab）
wsh layout off [--default]        # 解除绑定（或清除客户端默认预设）
wsh layout list | ls              # 列出预设、本工作区绑定、客户端默认预设
wsh layout rm dev                 # 删除预设
```

- 预设保存在 **Wave 配置目录下的 `layout-presets.json`**（`wcore.GetLayoutPresetsPath()`，原子写入）。
- 绑定关系存放在 workspace meta `layout:preset`；客户端默认预设存放在 client meta `layout:preset`。
- 绑定的预设会在 **Wave 启动阶段**（`ApplySavedLayoutsOnStartup()`，任何前端连接之前）重建；
  若该工作区同时存有布局快照，**快照优先**。窗口重开时只恢复快照（见 2.3）。
- 应用布局是**破坏性**的：目标 tab/工作区里现有的 block 会被销毁重建成 spec 描述的 block。
- 新增 RPC：`layoutcapture`、`layoutapply`、`workspacecapture`、`workspaceapply`、
  `workspacesavepreset`、`presetlist`、`presetget`、`presetdelete`、`layoutbind`、`layoutstatus`
  （`pkg/wshrpc/wshrpctypes.go`、`pkg/wshrpc/wshserver/wshserver.go`，TS 绑定在
  `frontend/app/store/wshclientapi.ts` 与 `frontend/types/gotypes.d.ts`）。
- 前端新增布局动作 `settree`（`frontend/layout/lib/layoutModel.ts`、`frontend/layout/lib/types.ts`、
  `pkg/wcore/layout.go`），后端写完布局树后会向在线前端推 `settree`，保证不重进窗口也能立刻生效。

示例（左边上下两个终端，右边一个网页）：

```json
{
  "tabs": [
    {
      "name": "dev",
      "layout": {
        "type": "row",
        "children": [
          {
            "type": "column",
            "children": [
              { "type": "leaf", "block": { "meta": { "view": "term", "controller": "shell", "cmd:cwd": "~" } } },
              { "type": "leaf", "block": { "meta": { "view": "term", "controller": "shell", "cmd:cwd": "~" } } }
            ]
          },
          { "type": "leaf", "block": { "meta": { "view": "web", "url": "https://github.com/" } } }
        ]
      }
    }
  ]
}
```

### 2.3 布局快照（保存 / 重载按钮）

- 标签栏工作区名右侧新增两个按钮：**保存布局**（💾）与**重载布局**（🔄，未保存过时置灰）。
  重载前会弹确认框，说明“所有 tab 和 block 将按 `保存时间` 重建、正在运行的命令会被停止并重启”。
- 快照存放在 workspace meta **`layout:snapshot`** 中（`{savedat, spec}`），因此**窗口关闭、标签页关闭、
  应用重启都不会丢失**；重开窗口（`CreateWindow`）时自动按快照重建，未保存过的布局改动会被丢弃。
- 对应 RPC：`workspacesavesnapshot`、`workspaceapplysnapshot`。
- 通用 Electron 确认框 `confirm-box`（`emain/emain-window.ts`、`emain/preload.ts`、
  `frontend/types/custom.d.ts`、`frontend/preview/mock/preview-electron-api.ts`）供前端复用。
- 按钮实现：`frontend/app/tab/workspacelayoutbuttons.tsx`，挂载点 `tabbar.tsx` / `vtabbar.tsx`（macOS 头部）。

> 快照保存的是**布局与 block meta**（view、controller、`cmd:*`、`url` 等），**不保存**终端滚动输出、
> 进程内存状态；重载相当于“按保存时的命令重新开一遍”。

### 2.4 `wsh reload [--tab]`

原地重启当前工作区（或当前 tab）里所有**有进程**的 block：终端块、`wsh run` 命令块、tsunami 块；
web/preview/sysinfo 等无进程的块会被跳过。**布局、block id、标题保持不变**，只是控制器被销毁重建、
命令重新执行。输出形如 `reloaded 3 block(s) in workspace (skipped 2 without a process, 0 failed)`，
有失败时退出码为 1。

### 2.5 `wsh` 在 `cmd` block 中的 tab/block 解析

上游 `wsh` 依赖环境变量 `WAVETERM_TABID` / `WAVETERM_BLOCKID`，而由 widget 创建的 `cmd:jwt` 类型 block
只带 JWT，于是 `wsh layout ...` 这类需要 tab 的命令会报 “no WAVETERM_TABID env var set”。
本改造让 `getTabIdFromEnv()` 在环境变量缺失时回退到 RPC context 里的 block id，并通过 `blockinfo`
查询它所属的 tab（结果缓存）；`resolveSimpleId()` 也做了同样的回退。

### 2.6 `waveai:toolautoapprove`

`settings.json` 里设置即可让 Wave AI 的工具调用（文件读写/删除等）跳过逐个批准弹窗：

```json
{
  "waveai:toolautoapprove": true
}
```

- 实现：`AIOPtsType.ToolAutoApprove` → `aiutil.CreateToolUseData()` 把 `needs-approval` 改写为
  `auto-approved`；仅影响原本需要批准的工具，本来就是自动执行的不变。
- 仍需在 AI 面板里开启 “Widget Access”；默认 `false`。
- 文档：`docs/docs/config.mdx`；schema：`schema/settings.json`；测试：`pkg/aiusechat/aiutil/aiutil_test.go`。

## 3. 常用操作速查

```sh
# 把所有 block 进程重启一遍（改了代码后）
wsh reload

# 只重启当前 tab
wsh reload --tab

# 当前布局导出看看
wsh layout dump -w > my-layout.json

# 存成预设并绑定，下次启动按它重建
wsh layout save dev
wsh layout use dev --default

# 解除绑定
wsh layout off
```

日常更多是点按钮：标签栏的 💾 保存布局、🔄 重载布局；工作区列表里 `x` 才是删除。

## 4. 数据与落盘位置

| 内容 | 位置 |
| --- | --- |
| 布局预设 | `<配置目录>/layout-presets.json`（`wsh layout list` 会打印实际路径） |
| 工作区绑定的预设 | workspace meta `layout:preset` |
| 客户端默认预设 | client meta `layout:preset` |
| 工作区布局快照 | workspace meta `layout:snapshot`（`{savedat, spec}`，unix 毫秒） |
| AI 自动批准 | `~/.config/waveterm/settings.json` 的 `waveai:toolautoapprove` |

## 5. 变更文件清单

**新增（后端）**

| 文件 | 作用 |
| --- | --- |
| `pkg/wcore/layoutspec.go` | 布局 spec 的捕获/应用、预设读写、工作区快照、启动时重建 |
| `cmd/wsh/cmd/wshcmd-layout.go` | `wsh layout dump/save/use/apply/off/list/rm` |
| `cmd/wsh/cmd/wshcmd-reload.go` | `wsh reload [--tab]` |
| `pkg/wcore/layoutspec_test.go` | 布局树构建/解析单元测试（row/column/leaf） |
| `pkg/wcore/layoutspec_integration_test.go` | spec 应用到真实 store 的端到端测试 |
| `pkg/wcore/snapshot_test.go` | 快照保存/重载、`CreateWindow` 恢复测试 |
| `pkg/wcore/window_test.go` | 关窗不丢工作区测试 |
| `pkg/aiusechat/aiutil/aiutil_test.go` | 工具自动批准测试 |

**新增（前端/文档）**

| 文件 | 作用 |
| --- | --- |
| `frontend/app/tab/workspacelayoutbuttons.tsx` | 标签栏“保存布局 / 重载布局”按钮 |
| `docs/docs/wsh-reference.mdx`（新增章节） | `reload`、`layout` 命令文档 |

**修改（后端）**

- `pkg/waveobj/wtype.go`：新增 `LayoutSpecNode` / `TabSpec` / `WorkspaceSpec`、`LayoutActionData.RootNode`
- `pkg/wcore/window.go`：`CloseWindow` 不再删工作区；`CreateWindow` 恢复快照 / 补 tab；`SwitchWorkspace` 保活
- `pkg/wcore/workspace.go`：新增 `EnsureWorkspaceSaved`；`DeleteWorkspace` 改为唯一删除路径
- `pkg/wcore/layout.go`：新增 `settree` 布局动作常量
- `pkg/wshrpc/wshrpctypes.go` / `pkg/wshrpc/wshserver/wshserver.go`：新增 13 个 RPC 及实现
- `pkg/wshrpc/wshclient/wshclient.go`：RPC 客户端包装（生成代码）
- `cmd/server/main-server.go`：启动阶段调用 `ApplySavedLayoutsOnStartup`
- `cmd/wsh/cmd/wshcmd-root.go`：`getTabIdFromEnv` / `resolveSimpleId` 的 JWT 回退
- `pkg/wconfig/metaconsts.go`、`pkg/wconfig/settingsconfig.go`、`schema/settings.json`：
  新增 `waveai:toolautoapprove`
- `pkg/aiusechat/uctypes/uctypes.go`、`pkg/aiusechat/usechat.go`、`pkg/aiusechat/aiutil/aiutil.go`：
  自动批准实现

**修改（Electron / 前端 / 文档）**

- `emain/emain-window.ts`：`openWorkspaceInNewWindow`、`confirm-box` IPC、重写 `delete-workspace`、空工作区补 tab
- `emain/preload.ts`、`frontend/types/custom.d.ts`、`frontend/preview/mock/preview-electron-api.ts`：
  `confirmBox` API
- `emain/emain-menu.ts`、`emain/emain-tabview.ts`：菜单/快捷键切换工作区改为开窗
- `frontend/app/tab/workspaceswitcher.tsx`、`workspaceswitcher.scss`、`vtabbar.tsx`、`tabbar.tsx`：
  打开窗口、删除按钮、布局按钮挂载
- `frontend/layout/lib/layoutModel.ts`、`frontend/layout/lib/types.ts`：`settree` 布局动作
- `frontend/app/store/wshclientapi.ts`、`frontend/types/gotypes.d.ts`：新 RPC 的 TS 绑定（生成代码）
- `docs/docs/wsh-reference.mdx`、`docs/docs/config.mdx`：命令与配置文档

## 6. 构建与验证

依赖：Go（后端/CGO）、Node.js + npm、[Task](https://taskfile.dev)、Windows 下构建 `wavesrv`
还需要 zig（sqlite 走 CGO）。

```sh
# 首次
npm install
task build:backend          # 构建 wavesrv + wsh（Windows 下 wavesrv 用 zig cc）
task electron:winquickdev   # 开发模式启动（或 task dev）

# 校验
npx tsc --noEmit            # 类型检查
go test -tags "osusergo,sqlite_omit_load_extension" ./pkg/wcore/... ./pkg/aiusechat/aiutil/...
```

Windows 上 `pkg/wcore` 的集成测试需要 CGO（go-sqlite3 是 stub 会直接失败），示例：

```powershell
$env:CGO_ENABLED = "1"
$env:CC = '"<zig 路径>\zig.exe" cc -target x86_64-windows-gnu'
go test -tags "osusergo,sqlite_omit_load_extension" ./pkg/wcore/... ./pkg/aiusechat/aiutil/...
```

本次提交前已执行：上述两项 Go 测试全部通过（`pkg/wcore`、`pkg/aiusechat/aiutil`）；
`npx tsc --noEmit` 仍有 **17 条上游既有的** `frontend/preview/**` 类型错误（`defaultconfig.ts`、
`processviewer.preview.tsx`、`preview-electron-api.ts` 的 `getPathForFile`），与本次改造无关，
上游 v0.14.5 原样代码同样报这些错。

## 7. 已知限制 / 注意事项

1. **应用预设、重载布局都是破坏性的**：会销毁并重建 block，正在运行的命令被中断后重新执行，
   未保存的终端输出会丢失。重载前有确认框，命令行 `wsh layout apply/use` 没有确认。
2. 快照保存的是布局 + block meta，**不是进程/屏幕状态**。
3. 绑定预设的“自动重建”发生在 **Wave 启动阶段**（后端启动时、前端连接前）；同一工作区若同时有
   快照，则快照优先。窗口在同一进程内重开时只按快照恢复 —— 需要“每次打开都重建”的场景请用快照按钮。
4. 没有图形化的预设编辑器：预设通过 `wsh layout dump` 导出后手改 JSON，或 `wsh layout save` 快照生成。
5. 预设文件在**本机配置目录**，不在仓库里（避免把个人路径/URL 提交上来），换机器需自行复制。
6. 由空/未命名工作区被自动补默认 name/icon/color，属于“保活”副作用；不想要可在工作区列表里显式删除。
7. Windows 下 `wavesrv` 构建依赖 zig（CGO），CI/换机时注意。

## 8. 与上游同步（维护方式）

- 仓库历史压成单个提交（改造前的上游基线不在历史里），对照上游用：

  ```sh
  git remote add upstream https://github.com/wavetermdev/waveterm.git
  git fetch upstream --tags
  git diff upstream/v0.14.5 --stat          # 看全部改造面
  git diff upstream/v0.14.5 -- pkg/wcore    # 按目录看
  ```

  第 5 节的文件清单就是改造面全集（`README.md` 本身被改写、上游原文保留为 `README.upstream.md`）。
- 改造代码集中在 **`pkg/wcore`、`pkg/wshrpc`、`cmd/wsh`、`emain`、`frontend/app/tab`**，
  与上游文件的重叠面较小；升级上游时可先 `git fetch upstream`，再按目录逐个 `git diff` 迁移。
- `frontend/types/gotypes.d.ts`、`pkg/wshrpc/wshclient/wshclient.go`、`frontend/app/store/wshclientapi.ts`
  是 `task generate` 生成物，改完 `pkg/wshrpc` 类型后需重新生成，不要手改。

## 9. 术语

- **workspace（工作区）**：一组 tab 的集合，现在与窗口一对一，长期存在。
- **tab**：标签页，内部是一棵布局树。
- **block**：布局树的叶子，一个终端/网页/编辑器等视图。
- **preset（预设）**：可命名的 `WorkspaceSpec`，存在配置目录，可绑定到工作区/客户端。
- **snapshot（快照）**：某个工作区“当前长什么样”的存档，存在该工作区的 meta 里。

## 10. 致谢与许可证

改造基于 [Command Line Inc.](https://commandline.dev) 开源的 Wave Terminal v0.14.5，
遵循 Apache-2.0 许可证发布，详见 [LICENSE](LICENSE)。上游文档与社区支持见
[waveterm.dev](https://www.waveterm.dev)。