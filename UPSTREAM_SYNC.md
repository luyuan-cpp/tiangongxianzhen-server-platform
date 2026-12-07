# 上游 `luyuan-cpp/xuanming-server-mmo` Bug 修复同步说明

本仓库 (`luyuan-java/tiangongxianzhen-server-platform`) 以 [`luyuan-cpp/xuanming-server-mmo`](https://github.com/luyuan-cpp/xuanming-server-mmo) `main` 分支提交 `d2e7c20ca19b669aed2e3872407e13962d6280aa` 为干净单提交基线建立（未携带 1.4+ GB 历史包袱），并保留 `upstream` 上游远端同步链路。

## 零侵入隔离纪律

1. **零修改上游原有文件**：《天工仙阵》全部新增局外业务（多渠道登录、版本化云存档、6 位房号开黑组队、良心商业化 0 数值校验与商城、永不过期游历通行证、全队春节视觉共鸣、独立战斗服建房/重连票据与签名结算回调）均严格隔离在 `go/tg_lobby/` 目录内。
2. **绝不依赖上游回合制战斗服**：《天工仙阵》是多人实时仙阵工坊塔防游戏，实时战斗逻辑由主控仓独立子模块 `server-battle/`（`tiangongxianzhen-server-battle`）承担，平台服仅通过轻量 HTTP + HMAC 签名票据/回调与其解耦对接。
3. **低冲突跟进上游 Bug 修复**：后续上游修复严重框架/并发/安全 Bug 时，可通过以下脚本按提交 SHA 或日期精准拉取并 cherry-pick，几乎零冲突。

## 同步上游 Bug 修复命令

```powershell
# 查看上游自基线以来的新提交
pwsh ./go/tg_lobby/scripts/sync_upstream_bugfix.ps1 -ListOnly

# 精准合入上游单个严重 Bug 修复提交
pwsh ./go/tg_lobby/scripts/sync_upstream_bugfix.ps1 -Commit <upstream_sha>
```

同步完成后请同步更新根目录 `.upstream-base-sha`。
