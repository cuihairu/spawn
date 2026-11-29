# I18N-DRAIN 存量中文注释翻译登记

目标：仓内 Go 非测试文件的存量中文注释 / log / error 字符串翻译为英文（语义保真）；
不动 UI i18n 资源与 wire 字段名（json tag 等）。批次 40 文件/批，非 _test.go 优先。

## 豁免口径（`// i18n-keep`）

不翻译的 CJK 行须在行尾加 `// i18n-keep` 并登记于此：

| 文件 | 行 | 内容 | 豁免原因 |
| --- | --- | --- | --- |
| `services/content-service/model/guidemodel.go` | 572–578, 589–595 | seed guide title/content/summary/author/tags (2 guides) | user-visible seed content data |
| `services/content-service/model/commentmodel.go` | 366–367, 377–378, 388–389 | seed comment author/content (3 comments) | user-visible seed content data |
| `services/content-service/internal/logic/createguidelogic.go` | 39 | `"未知用户"` | user-visible display-name fallback |
| `services/content-service/internal/logic/createcommentlogic.go` | 64 | `"未知用户"` | user-visible display-name fallback |

## 批次记录

| 批次 | 范围 | 文件数 | commit | 状态 |
| --- | --- | --- | --- | --- |
| 1 | `services/content-service/` (production .go files) | 29 | 84d7182 | CJK zero (exempt lines registered above); tests green; CI 46256626678 success |
| 2 | *TBD* | ≤40 | — | — |
