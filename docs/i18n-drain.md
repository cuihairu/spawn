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
| `services/community/internal/model/designseed.go` | 14–203 (168 lines) | 12 款游戏拆解种子全文（title/category/各模板节/作者名） | user-visible seed content data |
| `services/community/internal/model/postmodel.go` | 982–1001 (6 lines) | demo seed post titles/content/tags | user-visible seed content data |
| `services/community/internal/model/topicmodel.go` | 315–324 (4 lines) | seed topic names/descriptions | user-visible seed content data |
| `services/community/internal/moderation/wordfilter.go` | 16 | `DefaultBlockedWords` 词表 `赌博/诈骗/外挂/代练` | filter matching data (translating breaks the filter) |
| `services/promotions/internal/logic/activitylogic.go` | 274 | GP-306 预约提醒推送文案（`您预约的游戏有新活动「…」`） | user-visible notification content |
| `services/game-catalog/internal/logic/adminlogic.go` | 278 | 收藏游戏上线推送文案（`您收藏的游戏《…》已上线…`） | user-visible notification content |
| `services/game-catalog/internal/logic/adminlogic.go` | 358 | 预约游戏新版本推送文案（`您预约的游戏发布了新版本…`） | user-visible notification content |
| `services/game-catalog/internal/logic/partnerlogic.go` | 370 | 区服开服预约推送文案（`您预约的区服「…」已开服…`） | user-visible notification content |
| `services/game-catalog/internal/logic/userreviewlogic.go` | 421, 425 | 举报复核结果推送文案（评价保留/已移除） | user-visible notification content |
| `services/game-catalog/internal/logic/userreviewlogic.go` | 484 | 评价被移除推送文案（`您的评价因收到有效举报…`） | user-visible notification content |
| `services/game-catalog/internal/logic/userreviewlogic.go` | 495 | 评价恢复推送文案（`您被移除的评价已恢复…`） | user-visible notification content |
| `services/game-catalog/model/gamemodel.go` | 668, 682, 696, 710, 724, 738, 752, 766 (8 lines) | `defaultGameSeed` 8 款游戏中文简介（description 值） | user-visible seed content data inside a raw-string JSON const — `// i18n-keep` cannot be appended without corrupting the JSON payload, so the exemption is registered without an inline marker |
| `services/payments/internal/logic/statementlogic.go` | 280 | 对账单异议复核推送文案（`您的对账单异议已复核…`） | user-visible notification content |
| `services/payments/internal/logic/adminorderlogic.go` | 147 | `refund_requests.note` 展示值（`登记后由退款执行器经 Courier 管理面执行`） | DB-stored display value (echoed back in RefundView) |
| `services/payments/model/orderprojectionmodel.go` | 423 | 退款流水 note 展示值 `执行完成` | DB-stored display value |
| `services/api-gateway/internal/handler/sharelinkhandler.go` | 90 | 分享卡标题 `在 spawn 里看看这篇帖子` | user-visible share-card title (asserted by routes_share_integration_test.go:50) |
| `services/api-gateway/internal/handler/sharelinkhandler.go` | 99 | 分享卡描述回退值 `game 社区帖子分享：打开链接回到分享的帖子。` | user-visible share-card fallback description |
| `services/api-gateway/internal/handler/sharelinkhandler.go` | 45, 48, 49 | `shareCardPage` HTML 模板内 UI 文案 `spawn 社区` / `在 spawn 中打开` / `在浏览器中查看` | user-visible UI copy inside a raw-string template — `// i18n-keep` cannot be appended without altering rendered HTML (asserted by routes_share_integration_test.go:19); exemption registered without inline marker |

## 批次记录

| 批次 | 范围 | 文件数 | commit | 状态 |
| --- | --- | --- | --- | --- |
| 1 | `services/content-service/` (production .go files) | 29 | 84d7182 | CJK zero (exempt lines registered above); tests green; CI 46256626678 success |
| 2 | `services/community/` (production .go files, first 40 of 53) | 40 | 6623774 | CJK zero in edited files (5 exempt lines registered above); gofmt/vet clean; full-module `-race` green; CI 46985989861 success |
| 3 | `services/community/` rest + `services/user-service/` + `services/realtime-hub/` | 40 | 8d10723 | CJK zero in 3 dirs (184 exempt lines registered above); gofmt/vet clean; 5-module `-race` green; CI 47273121764 success |
| 4 | `services/promotions/` + `pkg/resilience/` + `deploy/sandbox/` (integrator, mock-game-server) + `services/user-service-rpc/` | 34 | 0d3663f | CJK zero in all 4 scopes (1 exempt line registered above); gofmt/vet clean; 5-module `-race` green + 2 standalone modules build/vet green (GOWORK=off); CI 47277282840 success |
| 5 | `services/game-catalog/` (first 40 of 48 by path order; + 4 coupled literals in `model/adminmodel.go`) | 40 | 1ef013b | CJK zero in edited files (7 exempt lines registered above); gofmt/vet clean; game-catalog `-race` green; upstream stubs in content-service/api-gateway synced; CI 47282878528 success |
| 6 | `services/game-catalog/` rest (model/ 7 files + `utils/auth.go`) | 8 | 93c8367 | CJK zero in game-catalog production files (8 seed lines registered above); gofmt/vet clean; `-race` green; CI 47288283606 success |
| 7 | `services/payments/` (first 40 of 43 by path order: logic/handler/svc/types/config/courier/channel/delivery/couponrec/courierscope/refundexec/analytics/notify/promotion + model/ 8) | 40 | c47098c | CJK zero in edited scope (3 exempt lines registered above); gofmt/vet clean; `-race` green; CI 47295832407 success |
| 8 | `services/data-panel/` (all 21) + `services/payments/` rest (model/statementmodel.go, payments.go) | 23 | 2f316b9 | CJK zero in both dirs (3 pre-registered exempt lines unchanged); gofmt/vet clean; 25-package `-race` green; CI 47299740712 success |
| 9 | `services/courier-adapter/` (all 21) + `services/api-gateway/` (first 19 by path order) | 40 | 913eaa4 | CJK zero in both scopes (5 exempt lines registered above — share-card copy + raw-string HTML template UI copy); test-assertion/stub syncs: courier-adapter routes_arms_test (token-empty body), servicecontext_arms_test (6 panic asserts), api-gateway 409 stub+assert → `username already exists`; gofmt/vet clean; both modules `-race` green; CI 47304529444 success |
| 10 | `services/api-gateway/` rest (internal/upload/upload.go, internal/users/routes.go) — **final batch, repo production-CJK zero** | 2 | 59394d5 | upload.go/upload_test.go 3 `Contains` asserts + Fatalf msgs synced to new English (`unsupported signing method`, `failed to create upload directory`, `failed to write upload file`); users/routes.go comments only; CJK residue now fully registered (seed-content / share-card / raw-string-template / display-value / filter-word exemptions); repo gofmt/vet clean; full-workspace 12-module `-race` green; CI 47307098157 success |

**Campaign total: 10 batches, 296 production .go files translated (29+40+40+34+40+8+40+23+40+2); every remaining CJK line in a non-test file is a registered exemption above.**
