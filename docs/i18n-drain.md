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
| `services/community/internal/logic/comment/comment_logic.go` | 103, 120 | notification content (`评论了《…》：…`, `回复了你的评论：…`) | user-visible notification content |
| `services/community/internal/logic/follow/follow_user_logic.go` | 54 | notification content (`关注了你`) | user-visible notification content |
| `services/community/internal/logic/post/like_post_logic.go` | 54 | notification content (`点赞了你的帖子《…》`) | user-visible notification content |
| `services/community/internal/model/designmodel.go` | 16 | `DesignCategories` values `卡牌`/`放置` | stored category values / client filter keys |

## 批次记录

| 批次 | 范围 | 文件数 | commit | 状态 |
| --- | --- | --- | --- | --- |
| 1 | `services/content-service/` (production .go files) | 29 | 84d7182 | CJK zero (exempt lines registered above); tests green; CI 46256626678 success |
| 2 | `services/community/` (production .go files, first 40 of 53) | 40 | 6623774 | CJK zero in edited files (5 exempt lines registered above); gofmt/vet clean; full-module `-race` green; CI 46985989861 success |
| 3 | *TBD* | 13 (rest of `services/community/`) | — | — |
