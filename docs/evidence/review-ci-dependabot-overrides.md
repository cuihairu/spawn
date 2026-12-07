# 验收证据：Dependabot 安全更新解析失败修复

Dispatch：`j1796550939spawn`、`j1796620960spawn`（repo=spawn）—— 同一 root-cause
（pnpm override 把 target 钉死）、同一修复（`e0d2ce5`），两单同指 docs 失败 run 47747088664 的收口。
失败对象：GitHub-native Dependabot 分组更新
`npm_and_yarn in /. for dompurify, glob, minimatch - Update #1759901845`
（run `47602687180`，head `4be5c3d`，branch main）

## 根因

失败错误表：

| dependency | latest-resolvable | lowest-non-vulnerable | 谁卡的 |
|---|---|---|---|
| `glob` | 14.0.2 | 14.0.6 | 自家 override `glob@>=9.0.0 <=14.0.1 -> 14.0.2` 把 target 钉死在 14.0.2 |
| `minimatch` | 3.1.5 | 4.2.5 | eslint 9 声明 `^3.1.5`；自家 override 地板 `>=7.0.0` 够不到 3.x |

补充：7–11.x 线的 override target 原本是 `11.0.1`，而 advisory 的
`>=11.0.0 <=11.0.6` / `>=11.0.3 <=11.0.7` / `>=11.0.6 <=11.0.9` 并集已覆盖 11.0.1——
即去年钉的针本身已进漏洞区间，需一并抬到 11.x 线最低安全版 **11.0.10**。

`dompurify` 名义上在 job 清单里，但 lockfile 实际解析已是 **3.5.0**（manifest 声明 `^3.5.0`，
旧 override `dompurify@<3.4.17` 是死代码、不匹配），不在错误表，未改动。

## 改动（自有 commit）

`e0d2ce5`（作者 cuihairu）——`package.json` + `pnpm-lock.yaml`：

```json
"minimatch@>=3.0.0 <4.2.5":  "4.2.5",    // 新增：eslint 9 的 3.x 线
"minimatch@>=7.0.0 <11.0.10": "11.0.10",  // 原 11.0.1 -> 11.0.10
"glob@>=9.0.0 <=14.0.6":     "14.0.6"     // 原 14.0.2 -> 14.0.6
```

`2043b5e`（作者 cuihairu）——`docs/evidence/review-794-restart-policy.md`：
本单派单期间发现 `docs.yml` 因该证据文档里的字面 <code v-pre>{{.HostConfig...}}</code> 被 VitePress
当 Vue 插值解析而红，用 `<code v-pre>` 包起来修复（与本仓既有 audit 文档同约定）。

## 验证（本地真装真跑）

跨 major（minimatch 3.x → 4.2.5）不是拍脑袋：先确认 eslint 栈只用稳定面
（`minimatch.Minimatch` / `.match()`，无 `.matchOne`/`.hasMagic` 等内部面），
且替代方案（升 eslint 9→10）会撞 `eslint-plugin-import@2.32.0` 的 peer 上限 `^9`，
故走 override。

```
corepack pnpm install --frozen-lockfile           -> exit 0（CI 同款）
pnpm --dir apps/web-client exec eslint .           -> exit 0
pnpm --dir apps/mobile-app  exec eslint .           -> exit 0
pnpm --dir apps/web-client  exec tsc -b            -> exit 0
pnpm --dir apps/mobile-app  exec tsc --noEmit      -> exit 0
pnpm --dir docs run build                          -> exit 0（builder complete）
```

解析结果核对（`pnpm-lock.yaml`）：`glob@14.0.6`、eslint 线 `minimatch@4.2.5`、
7–11.x 线 `minimatch@11.0.10`；无残留 `3.1.5` / `11.0.1` / `glob@14.0.2`。

## 证据（远端）

- 失败run：https://github.com/cuihairu/spawn/actions/runs/47602687180
- 修复 push：`main` `e0d2ce5`（overrides）+ `2043b5e`（docs 转义）+ `674fd49`（本证据）
- 修复后 CI（`e0d2ce5`）：https://github.com/cuihairu/spawn/actions/runs/47804971384
  —— `gofmt + build + test` ✓（2m39s）、`web + mobile lint + typecheck` ✓（37s）。
  该 job 的 lint/typecheck 门即在本机用**强制后的 minimatch 4.2.5** 复现通过。
- docs 转义修复（`2043b5e`）后 docs workflow 转绿：
  - 失败 run（`c892e46`，`build` job 红）：https://github.com/cuihairu/spawn/actions/runs/47747088664
  - 修复后 docs run（`2043b5e`）：https://github.com/cuihairu/spawn/actions/runs/47805902180 ✅
  - 证据文档自身 `{{ }}` 同款坑（`674fd49`）：https://github.com/cuihairu/spawn/actions/runs/47807434489 ✅
  - 记录本 CI 结果（`0aa202a`）：https://github.com/cuihairu/spawn/actions/runs/47809283115 ✅

## 诚实声明

GitHub-native Dependabot 分组更新走 schedule 触发、无 checked-in workflow 文件、
不可 `gh run rerun` 打到新 commit。故"下一次依赖扫描不再报
`security_update_not_possible`"需等调度器下个周期自然发生；本单能给出的是：
失败错误表里两条阻塞（glob→14.0.6、minimatch→4.2.5）已在新 lockfile 中彻底满足，
且 CI 与 docs 的实实在在的 gate 均本地复现绿。