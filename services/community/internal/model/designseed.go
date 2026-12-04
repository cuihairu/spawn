package model

import "fmt"

// DESIGN-001 first batch of breakdown seeds: 12 representative games × 5
// categories. The content records only publicly verifiable design facts
// (mechanical structure, published operating stance), with source type
// annotated; no internal numbers are invented (drop rates/revenue/retention
// etc. never appear as concrete figures). Written on empty-table startup.

// seedDesignBreakdowns holds the first batch of breakdown content.
var seedDesignBreakdowns = []*DesignBreakdown{
	{
		GameTitle: "原神", Category: "MMORPG", // i18n-keep
		Summary:       "开放世界 + 抽卡驱动的多角色收集：以「探索-解谜-战斗」三明治结构把开放世界跑图和角色养成互相供血，版本化内容更新维持长线节奏。",                                         // i18n-keep
		CoreLoop:      "日常委托/树脂清空（短）→ 版本活动与地图探索（中）→ 抽新角色/武器并为其刷圣遗物（长）。三层循环以「树脂」体力锚点耦合：世界探索产出原石（抽卡通货），抽卡产出角色，角色变强又解锁更高效的探索与深境螺旋挑战。", // i18n-keep
		Progression:   "角色等级/天赋/圣遗物三轨并行：前两轨线性可预期（经验书/技能材料），圣遗物是随机词词条驱动的长线追逐（主副词条随机），为肝度与氪度之外提供「运气」这条第三进度轴。",                        // i18n-keep
		Economy:       "产出侧：原石（活动/探索/深境螺旋）/摩拉/经验书；回收侧：抽卡消耗原石、天赋升级消耗摩拉。原石同时有免费与付费两条获取管道，免费管道按版本节奏精确排布以维持 F2P 期望值。",                  // i18n-keep
		Combat:        "四角色切换 + 元素反应：核心深度不在单角色操作而在「元素附着-反应」的队伍组合化学，用元素交互矩阵（蒸发/融化/感电等）把配队变成可研究的内容。",                                 // i18n-keep
		GrowthLines:   "角色（命座/天赋/等级）、武器、圣遗物三线互相独立又共同决定输出，玩家可按资源自由选线；命座为重氪提供明确付费纵深。",                                                // i18n-keep
		Social:        "弱社交：联机合作副本与好友互访，但不做公会/大型团本；社交被有意压浅以服务单人叙事体验。",                                                              // i18n-keep
		Monetization:  "角色限定卡池（含大小保底）为主，皮肤/月卡/战令为辅。付费设计锚定「角色收集与强度」双驱动，池子按版本节奏轮换制造窗口期稀缺。",                                           // i18n-keep
		Fairness:      "PVE 为主无直接玩家对玩家数值对抗，付费强度不影响他人体验；深境螺旋满星对付费与练习都有回报，公平性争议集中在抽卡概率公示与保底机制透明度（官方已公开概率与保底规则）。",                     // i18n-keep
		WorthStealing: "「体力锚点耦合三层循环」的设计——用一种可再生资源把探索、养成、挑战串成因果链；以及版本化内容节奏与免费通货排布的精确联动。",                                            // i18n-keep
		Pitfalls:      "圣遗物随机词条长线拖垮中后期日常体验（刷同本重复度高）；树脂限制了重度玩家的单日游戏时长上限，社区长期存在「肝不动/闲得慌」两极抱怨。",                                       // i18n-keep
		Sources:       "公开来源：官方版本公告与活动说明、官方 Wiki 与社区攻略站（Bilibili/HoYoLAB）公开讨论。",                                                    // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                                                  // i18n-keep
	},
	{
		GameTitle: "魔兽世界", Category: "MMORPG", // i18n-keep
		Summary:       "MMORPG 社交结构教科书：以副本/团本分工（坦克-治疗-输出三角）为核心，把「人和人的组织成本」本身做成终局内容。",                       // i18n-keep
		CoreLoop:      "日常/周常（短）→ 5 人副本与大秘境（中）→ 团本开荒与赛季装等爬升（长）。团本是内容金字塔顶：需要 20-30 人组织的排期、分工与试错，产出版本最顶级装备。", // i18n-keep
		Progression:   "双轨：装备等级（数值垂直成长）+ 赛季机制（大秘境词缀/荣誉装备水平压缩）。每个资料片重置装等以重新洗牌进度，职业天赋树多次重构维持新鲜感。",            // i18n-keep
		Economy:       "金币产出（任务/副本/拍卖行交易）与回收（装备修理/坐骑/分解材料）；拍卖行是玩家间生产-制造-消耗闭环的核心枢纽，采集/制造专业提供非战斗进度线。",        // i18n-keep
		Combat:        "仇恨三角（坦/奶/ DPS）分工是底层骨架；现代版本以技能轴（施法时间/GCD）+ 移动战机制考验执行精度。大秘境把 PvE 做出了类竞技场的时间压力。",      // i18n-keep
		GrowthLines:   "装备、专业、坐骑/幻化收集、声望四线；幻化与坐骑是无数值的收集型长线，服务身份表达。",                                        // i18n-keep
		Social:        "最强项：公会组织、固定团、开荒协作把社交成本做成内容本身；社区自发形成 DKP/工会管理文化。",                                   // i18n-keep
		Monetization:  "订阅时长 + 资料片买断 + 商城（坐骑/幻化/服务），纯外观与服务型付费，不卖数值。",                                       // i18n-keep
		Fairness:      "数值付费不做，公平性建立在「时间投入 → 装备」的确定性兑换上；争议点在职业平衡轮换与大秘境词缀的难度波动。",                            // i18n-keep
		WorthStealing: "「把组织成本做成终局内容」——大团本玩法无法被单机化复制，是 MMORPG 社社交护城河的经典解法；幻化系统证明纯收集线可以承载长期留存。",             // i18n-keep
		Pitfalls:      "团本组织门槛把休闲玩家挡在终局内容之外（后来大秘境/随机团本都是对这个门槛的修补）；资料片间隔期内容真空导致订阅数波动。",                      // i18n-keep
		Sources:       "公开来源：官方补丁说明与开发者访谈、Wowhead/IcyVeins 等公开攻略社区。",                                       // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                          // i18n-keep
	},
	{
		GameTitle: "最终幻想14", Category: "MMORPG", // i18n-keep
		Summary:       "以主线剧情为骨架的 MMORPG：把「内容消耗节奏」设计成订阅产品的主体验，副本机制强调全员背板与团队执行的教学曲线。",           // i18n-keep
		CoreLoop:      "主线/支线剧情（阶段）→ 装等追赶（周常副本/尘晶）→ 高难副本（零式/绝本）开荒（长线）。剧情段落是内容主体，副本围绕剧情节点投放。",   // i18n-keep
		Progression:   "装等垂直成长 + 职业多修（一个账号全职业）；高难副本以「绝本」提供跨版本长线荣誉目标（限时首杀竞速 + 专属称号/坐骑）。",        // i18n-keep
		Economy:       "金币 + 尘晶通货体系，采集/制作（工匠）专业链条完整，装备可制造可交易，产消闭环与金碟游乐场等金币回收设施并行。",             // i18n-keep
		Combat:        "全局 GCD 节奏 + 确定性机制（地面预警/转火/分摊/引导），机制设计公开可背板；副本难度曲线强调「从普通到零式」的教学连续性。",    // i18n-keep
		GrowthLines:   "职业等级/装备/工匠采集/金碟游乐场/幻卡与坐骑收集多线并行，玩家可完全按口味自选主线。",                          // i18n-keep
		Social:        "部队（公会）+ 拾荒团的师徒体系 + 房屋与庭园系统把社交沉淀到「共同空间」；社区氛围运营（国际服玩家活动）被视为留存核心。",        // i18n-keep
		Monetization:  "订阅 + 资料片买断 + 商城外观，不卖数值；试玩版覆盖基础内容作为获客漏斗。",                               // i18n-keep
		Fairness:      "数值付费不做；高难内容靠技能与组织而非投入时长垄断，绝本首杀竞速有明确规则。",                                // i18n-keep
		WorthStealing: "「高难副本 = 公开机制的考试」设计哲学——机制透明使攻略社区与官方内容共生；师徒与共同空间系统是低成本高粘性的社交沉淀方案。",       // i18n-keep
		Pitfalls:      "前期主线任务冗长（数小时跑腿）劝退新玩家（官方多次压缩）；内容消耗型结构导致版本末期「等版本」真空。",                    // i18n-keep
		Sources:       "公开来源：官方 Letter from the Producer 直播与补丁说明、官方 Wiki 与社区攻略（FF Logs 公开数据）。", // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                              // i18n-keep
	},
	{
		GameTitle: "英雄联盟", Category: "MOBA", // i18n-keep
		Summary:       "5v5 对称竞技的顶层设计样本：以「英雄池 × 装备树 × 地图资源博弈」三轴产生组合爆炸，用赛季重置与版本补丁维持动态平衡。",                         // i18n-keep
		CoreLoop:      "单局 30-40 分钟完整对局（运营-团战-终结）→ 段位爬升（赛季制）→ 版本更新学习新 meta。局内循环（对线补刀-游走支援-大小龙资源置换-团战）是自闭环的即时策略。", // i18n-keep
		Progression:   "局外成长只有账号级（英雄/皮肤收集 + 段位），数值成长完全局限在局内（等级/装备），保证每局公平起点；赛季重置把爬升做成周期性内容。",                     // i18n-keep
		Economy:       "局内金币经济（补刀/击杀/被动收入 → 装备购买）是即时策略的核心权衡；局外蓝色精萃/点券仅服务收集，不进对局。",                                // i18n-keep
		Combat:        "技能组合（QWER+召唤师技能）+ 走 A/取消后摇等操作深度 + 视野与地图资源博弈；英雄克制关系与阵容组合（开团/保排/分推）构成 BanPick 策略层。",        // i18n-keep
		GrowthLines:   "英雄熟练度/段位/皮肤收藏；成长外显主要在段位与荣誉系统（行为分）。",                                                      // i18n-keep
		Social:        "开黑车队、战队/电竞生态、观赛系统；双排/五排组队把社交直接做进核心玩法。",                                                   // i18n-keep
		Monetization:  "纯外观（皮肤/通行证），严格不卖数值——竞技公平是 MOBA 商业化的底线，皮肤按英雄热度定价梯度。",                                      // i18n-keep
		Fairness:      "局内完全对称（数值零付费）；平衡靠高频版本补丁动态调节，职业赛场与路人局 meta 分层管理。争议集中在匹配机制（ELO/MMR 透明度）。",                  // i18n-keep
		WorthStealing: "「数值成长锁进单局」的公平结构 + 赛季重置制造的周期性目标感；BanPick 把策略深度前置于对局开始。",                                   // i18n-keep
		Pitfalls:      "新手学习曲线陡峭（百名英雄+装备树），入门引导长期是痛点；单局时长与失败挫败感（挂机/演员）考验行为治理。",                                   // i18n-keep
		Sources:       "公开来源：官方版本公告与开发者博客（Riot Games）、官方赛事数据与公开攻略社区。",                                            // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                                // i18n-keep
	},
	{
		GameTitle: "王者荣耀", Category: "MOBA", // i18n-keep
		Summary:       "MOBA 手游化改造范本：把端游 MOBA 压缩进 15-20 分钟单局（地图缩小/装备简化/自动补刀），并围绕移动端社交关系链设计组队与观战。", // i18n-keep
		CoreLoop:      "15 分钟级单局 → 段位爬升 → 版本英雄/装备调整学习。相对端游压缩了运营层（兵线节奏加快、地图资源更密集），提高团战频率以适配碎片时间。",  // i18n-keep
		Progression:   "账号级符文（铭文）提供轻量局外数值（可免费累积，也有付费加速通道），其余数值成长全部锁在局内；段位与巅峰赛构成爬升双轨。",             // i18n-keep
		Economy:       "局内金币简化（自动增长为主）；局外金币/钻石/点券三层通货，英雄可用金币或点券获取——免费管道确定、付费管道加速。",                // i18n-keep
		Combat:        "轮盘施法 + 锁定目标的混合操作降低移动端门槛；地图缩小与大龙/暴君资源点使团战密度高于端游。",                          // i18n-keep
		GrowthLines:   "英雄池/铭文/段位/荣耀战力（英雄地区排名）；战力排行榜是本土化独创的荣誉线。",                                  // i18n-keep
		Social:        "关系链组队（微信/QQ 好友）+ 亲密关系系统 + 观战与回放，社交传播是获客与留存的双引擎。",                          // i18n-keep
		Monetization:  "皮肤为主（带轻属性加成的历史设计已收敛为纯外观）、英雄解锁加速、战令；商业化强度高但竞技层保持免费可赢。",                     // i18n-keep
		Fairness:      "铭文局外数值是主要公平性争议点（免费可满但周期长）；匹配机制与「勇者积分」保底设计缓解挫败。",                           // i18n-keep
		WorthStealing: "端游玩法移动端压缩的取舍清单（时长/地图/操作三分简化）；关系链社交与 MOBA 组队的天然耦合。",                        // i18n-keep
		Pitfalls:      "铭文系统的新老玩家差距；赛季末冲分与演员/代练治理压力大；英雄平衡受赛事与商业化双重牵引。",                            // i18n-keep
		Sources:       "公开来源：官方版本公告与体验服说明、公开赛事数据与攻略社区。",                                           // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                 // i18n-keep
	},
	{
		GameTitle: "率土之滨", Category: "SLG", // i18n-keep
		Summary:       "赛季制沙盘 SLG 的开创者：以「全服一张地图 + 同步行军实时博弈」为底，把同盟组织、外交与赛季重置做成核心循环，付费深度大但强调策略而非纯数值碾压。", // i18n-keep
		CoreLoop:      "日常土地置换与练级（短）→ 同盟攻防战役（周）→ 赛季征服目标（季度）。赛季末结算重置地图与武将等级，只保留卡牌收藏，把长线竞争切成可再入场的周期。",   // i18n-keep
		Progression:   "武将卡池（属性/战法/兵种适性）+ 觉醒/兵种进阶的垂直养成；赛季制让数值优势周期性稀释，策略与组织力补偿数值差距。",                   // i18n-keep
		Economy:       "资源五维（木材/铁矿/石料/粮草/铜钱）产出-建设-征兵循环；铜钱用于抽卡转化，付费直接加速卡池收集。",                          // i18n-keep
		Combat:        "行军时间真实流逝的大地图同步博弈：侦察-铺路-要塞-集火的操作链条，把「时序与情报」做成核心策略资源；战法搭配（技能组合）是卡牌层深度。",         // i18n-keep
		GrowthLines:   "武将收集/战法研究/兵种科技/同盟职位与个人声望多线。",                                                  // i18n-keep
		Social:        "同盟是玩法本体：管理与外交成本极高，政治谈判（同盟间条约）是公开策略层；游戏外社群（贴吧/同盟频道）深度绑定。",                      // i18n-keep
		Monetization:  "武将卡池 + 赛季卡包，付费深度大；官方通过赛季重置与「非付费玩家也可通过策略与时间追赶」的话术管理公平性争议（大R优势客观存在，是品类公认痛点）。",   // i18n-keep
		Fairness:      "数值付费优势明显但被赛季稀释；组织力（同盟强度）在战役层可覆盖个体数值差——公平性口碑在 SLG 品类中相对较好，但抽卡概率与重复卡转化仍受批评。",    // i18n-keep
		WorthStealing: "「赛季制重置」解决 SLG 后期死服问题的方案已成品类标准；把外交与组织成本做成公开策略层。",                               // i18n-keep
		Pitfalls:      "新手前 72 小时学习成本极高（需同盟收留）；卡池重复卡转化体验差；同盟解体对个体体验的毁灭性打击。",                           // i18n-keep
		Sources:       "公开来源：官方赛季公告与开发者访谈、公开攻略社区（网易官方社区/贴吧）。",                                         // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                     // i18n-keep
	},
	{
		GameTitle: "部落冲突", Category: "SLG", // i18n-keep
		Summary:       "基地建设 + 非同步进攻的轻 SLG：把「防御阵型设计」与「进攻配兵解谜」做成互为攻防的双人对弈，公会战（部落战）提供周期性集体目标。",        // i18n-keep
		CoreLoop:      "采集/清树（短）→ 搜掠进攻赚资源（中）→ 建筑升级 + 部落战（长）。进攻不直接操纵单位战斗，而是「部署-观望」的非同步解谜，单局短而策略密度高。", // i18n-keep
		Progression:   "大本营等级制（逐级解锁建筑/兵种/法术），升级队列计时制造回访节奏；建筑等级即进度，无卡池随机性。",                          // i18n-keep
		Economy:       "金币/圣水/暗黑重油三资源，产出（采集器+进攻掠夺）与回收（建筑/兵营）闭环清晰；护盾机制保护离线资源，管理攻防节奏。",                // i18n-keep
		Combat:        "阵型设计（迷宫/引导/集火）与配兵克制（空中/地面/法术组合）是纯策略对抗；侦察与留兵收尾是操作深度所在。",                      // i18n-keep
		GrowthLines:   "大本营主线 + 建筑等级 + 英雄等级 + 部落勋章；夜世界（建筑大师基地）提供第二条进度线。",                            // i18n-keep
		Social:        "部落（公会）捐赠援军、部落战对阵、部落联赛——捐赠机制让老带新有直接玩法收益，是公会沉淀的经典设计。",                         // i18n-keep
		Monetization:  "宝石（加速队列/买资源/换工人）+ 月卡黄金令牌；付费压缩时间而非改变对抗强度，对局公平性保持在同本 matchmaking 层。",          // i18n-keep
		Fairness:      "同段位对战按大本/防御权重匹配，数值付费主要省时间；公平性口碑好，争议集中在加速滚雪球与「工人」数量门槛。",                      // i18n-keep
		WorthStealing: "「阵型设计即内容」——玩家自产防御谜题给全服当内容；部落捐赠把社交利他做成收益机制。",                                 // i18n-keep
		Pitfalls:      "升级队列长线等待后期枯燥；进攻解谜在满级阵型池固化后新鲜感下降；部落战匹配权重长期被研究出「速本」等制度套利。",                    // i18n-keep
		Sources:       "公开来源：Supercell 官方更新说明与开发者博客、公开攻略社区（Wiki/Reddit）。",                           // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                   // i18n-keep
	},
	{
		GameTitle: "炉石传说", Category: "卡牌", // i18n-keep
		Summary:       "回合制卡牌对战的商业化标杆：以「英雄技能+法力曲线」的极简规则承载组合爆炸，扩充包轮换与标准/狂野模式管理卡池熵增。",                   // i18n-keep
		CoreLoop:      "单局对局（5-15 分钟）→ 天梯爬升/竞技场 → 新版本构筑迭代。构筑（deckbuilding）本身是核心内容，天梯 meta 循环靠版本补丁驱动。", // i18n-keep
		Progression:   "卡牌收集 + 天梯段位 + 通行证经验；数值无局外成长，纯收集与荣誉线。",                                         // i18n-keep
		Economy:       "金币/尘（分解合成）/卡包：免费管道（日常任务/赛季奖励）与付费卡包并行；分解系统给重复卡兜底价值，是卡牌经济的关键缓冲设计。",              // i18n-keep
		Combat:        "法力值每回合+1 的资源曲线 + 随机性（抽牌/发现/随机效果）制造戏剧性；职业特色（英雄技能差异）保证身份辨识度。",                   // i18n-keep
		GrowthLines:   "收藏完成度/天梯段位/竞技场胜场/成就系统；狂野与标准双模式分割卡池生命周期。",                                      // i18n-keep
		Social:        "好友对战、观战、赛事生态；酒馆战棋（自走棋模式）提供零卡牌门槛的副玩法获客层。",                                      // i18n-keep
		Monetization:  "卡包/预购合集/竞技场门票/通行证；卡池轮换（标准模式）既控平衡又维持付费节奏——「版本强度税」是品类公认商业化杠杆。",                  // i18n-keep
		Fairness:      "付费直接买卡组强度，公平性靠免费管道产出的最低限完整卡组兜底；平衡补丁响应速度与随机性大小是长期争议。",                          // i18n-keep
		WorthStealing: "卡池熵增管理的「标准/狂野」双轨制；分解兜底让抽卡负反馈可控；酒馆战棋证明同一 IP 下可用零门槛副玩法拓客。",                      // i18n-keep
		Pitfalls:      "新版本 full-budget 卡组门槛抬高免费玩家体验；随机性过强的对局（神抽翻盘）损害竞技叙事；退环境卡牌价值清零的玩家预期管理。",          // i18n-keep
		Sources:       "公开来源：Blizzard 官方补丁说明与开发者访谈、公开赛事数据（HSReplay 等）。",                               // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                     // i18n-keep
	},
	{
		GameTitle: "杀戮尖塔", Category: "卡牌", // i18n-keep
		Summary:       "Roguelike 卡牌构筑的单机标杆：以「三层地图-事件-精英-首领」的路线选择 + 卡牌取舍（删牌比加牌更珍贵）把构筑深度做成了确定性策略。",   // i18n-keep
		CoreLoop:      "单局爬塔（60-90 分钟）→ 解锁新卡/角色 → 挑战更高 ascension 等级。局内构筑是完整策略体验，局外解锁只扩不强化（无数值膨胀）。",  // i18n-keep
		Progression:   "局内卡组从初始小牌组成长；ascension 等级（难度阶梯）提供 20 级长线挑战，解锁制不破坏对局平衡——单机卡牌的长线设计范本。",        // i18n-keep
		Economy:       "局内金币（战斗/事件产出 → 商店买卡/删卡）+ 遗物（被动效果）经济；删牌服务（商店）是设计亮点：卡组质量靠做减法。",                // i18n-keep
		Combat:        "能量-手牌-出牌顺序的资源规划 + 意图系统（敌人下回合行动公开）把 RNG 转化为可计算风险；buff/debuff 连锁与部位破坏提供组合深度。", // i18n-keep
		GrowthLines:   "角色（4 基础职业）× ascension × 每局构筑组合；统计面板（胜率/连胜）服务自我挑战。",                          // i18n-keep
		Social:        "Daily Climb（每日固定种子挑战）提供异步排行榜社交；玩家社区以攻略/构筑分享为主（Mod 生态丰富）。",                   // i18n-keep
		Monetization:  "买断制，无内购——设计完全服务体验而非付费曲线，是对比 F2P 卡牌商业化思路的反例样本。",                              // i18n-keep
		Fairness:      "单机无公平性问题；难度公开（意图系统/种子）使策略可复盘，「好的随机」设计哲学值得对照研究。",                             // i18n-keep
		WorthStealing: "「删牌 > 加牌」的反直觉构筑经济学；意图系统把随机变成决策素材；难度阶梯（ascension）不靠数值膨胀做长线。",                 // i18n-keep
		Pitfalls:      "美术/内容量支撑的重复可玩性依赖组合深度（上手期单职业体验单调）；移动端单局时长偏长。",                                // i18n-keep
		Sources:       "公开来源：开发者（Mega Crit）公开设计博客与更新日志、公开攻略社区。",                                     // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                   // i18n-keep
	},
	{
		GameTitle: "游戏王 MASTER DUEL", Category: "卡牌", // i18n-keep
		Summary:       "规则深度天花板级别的收集卡牌：以「连锁/时点/特殊召唤体系」的复杂裁决承载 25 年规则演化，单局短但局外学习曲线极陡，商业化用大卡池 + 单卡合成兜底。", // i18n-keep
		CoreLoop:      "单局对局（数分钟，回合数少但单回合操作密度高）→ 天梯/活动赛 → 构筑迭代与补强包跟进。构筑层（主卡组/额外卡组/sideboard）是主要策略空间。",  // i18n-keep
		Progression:   "卡牌收集（UR/SR…Rarity 分层）+ 天梯段位 + 活动奖励；无局外数值，纯收集与竞技荣誉。",                            // i18n-keep
		Economy:       "宝石通货（免费任务/付费充值）抽卡包 + CP（Craft Point）分解合成指定卡——合成兜底让「精准补卡」可行，负反馈比纯抽卡可控。",         // i18n-keep
		Combat:        "连锁与时点裁决、特殊召唤多轴（融合/同调/超量/灵摆/链接）构成规则深度；先攻优势与手坑（打断卡）博弈是现代游戏王的节奏核心。",               // i18n-keep
		GrowthLines:   "卡池收藏深度/竞技段位/活动成绩；单人模式（历程/挑战）提供规则教学与免费产出。",                                      // i18n-keep
		Social:        "好友对战/锦标赛/观战；社区以构筑分享与 rulings（裁决讨论）为主。",                                         // i18n-keep
		Monetization:  "卡包 + 精准合成双轨：大卡池维持付费广度，合成系统照顾竞技精准需求； prohibition（禁限卡表）定期重置 meta 拉动补强包消费。",       // i18n-keep
		Fairness:      "付费买卡组强度，合成兜底使免费竞技可行但周期长；环境节奏（一回合翻盘 combos）对新手极不友好是公平性观感的主要来源。",                 // i18n-keep
		WorthStealing: "「抽卡 + 合成兜底」的双轨经济是收集卡牌负反馈管理范本；单人模式作为规则教学与免费通货产出的双重载体。",                          // i18n-keep
		Pitfalls:      "规则复杂度对新玩家劝退（连裁决都需社区科普）；先攻压制型 meta 下后手体验差；卡池更新节奏追平实卡环境导致免费玩家追赶焦虑。",              // i18n-keep
		Sources:       "公开来源：Konami 官方公告与禁限卡表、公开裁决数据库（Yugipedia 等）。",                                   // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                      // i18n-keep
	},
	{
		GameTitle: "剑与远征", Category: "放置", // i18n-keep
		Summary:       "挂机 + 卡牌收集的 Idle 标杆：以「离线收益 + 体力溢出保护」尊重碎片时间，用阵营克制与共鸣水晶让卡池收集与长线养成互锁。",              // i18n-keep
		CoreLoop:      "挂机收益领取（短）→ 推图/爬塔挑战（中）→ 阵容养成与卡池抽取（长）。挂机产出（经验/金币/抽卡券）把「不在线时间」变成进度，回访节奏由离线收益上限管理。", // i18n-keep
		Progression:   "英雄等级绑定共鸣水晶（五人队最低等级共享）——这个设计让新卡即战力、养卡不浪费，是收集卡牌养成的经典解法；专属装备/家具提供后期纵深。",            // i18n-keep
		Economy:       "钻石（抽卡）/金币/经验/装备尘多通货；挂机为主产出、活动为脉冲产出，付费加速抽卡收集。",                                   // i18n-keep
		Combat:        "五人站位 + 阵营克制 + 技能释放顺序的半自动战斗；玩家操作集中在阵容/站位/神器配置，战斗本身观赏化。",                          // i18n-keep
		GrowthLines:   "英雄收集/共鸣等级/专属装备/王座之塔/异界迷宫多线并行；长线靠新英雄与新系统轮换维持。",                                   // i18n-keep
		Social:        "公会（雇佣英雄/公会商店）+ 好友互赠，社交轻量化但给挂机循环补充资源通道。",                                         // i18n-keep
		Monetization:  "卡池 + 月卡 + 战令 + 新英雄首发卡池；「共鸣水晶」降低抽卡沉没成本焦虑，反而提升抽卡意愿——商业化与养成设计的耦合范本。",               // i18n-keep
		Fairness:      "PVE 为主无玩家对抗数值，付费加速进度；排行榜竞争层的付费差距客观存在。",                                          // i18n-keep
		WorthStealing: "共鸣水晶（等级共享）把卡池沉没成本降到最低的设计；离线收益上限作为回访节奏控制器。",                                      // i18n-keep
		Pitfalls:      "中期卡池稀释后重复英雄价值低；挂机玩法本质单调，长线留存完全押注新内容轮换；数值膨胀随新英雄迭代加速。",                            // i18n-keep
		Sources:       "公开来源：Lilith 官方公告与版本说明、公开攻略社区。",                                                  // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                       // i18n-keep
	},
	{
		GameTitle: "最强蜗牛", Category: "放置", // i18n-keep
		Summary:       "放置 + 收藏图鉴 + 玩梗叙事的融合样本：用高密度文本幽默与收藏完成度驱动，把「放置数值增长」包装成探索解锁的叙事奖励。",             // i18n-keep
		CoreLoop:      "挂机资源领取 → 探索章节推进（事件/资源/图鉴碎片）→ 收藏品激活与形态进化。探索产出的不只是数值还有文本叙事，把 Idle 的数值增长叙事化。", // i18n-keep
		Progression:   "蜗牛形态进化（多阶变身）+ 属性五维（人气/攻击/防御/文化/科技）+ 收藏图鉴完成度——收藏本身是进度轴，非数值收藏也计分。",           // i18n-keep
		Economy:       "黑蝌蚪/资源材料/抽奖券多通货；探索产出与收藏激活互相转化，付费主要加速收藏与抽取。",                                // i18n-keep
		Combat:        "极简自动战斗（属性对撞），战斗乐趣让位给收集与叙事；Boss 战以属性门槛+克制道具呈现。",                             // i18n-keep
		GrowthLines:   "形态进化/图鉴/家园建设/伙伴收集；长线靠版本章节与联动活动（IP 联动是内容主轴）。",                               // i18n-keep
		Social:        " Mailbox/好友/沙龙等轻社交，主要承接广告式玩梗传播——社交设计服务于话题营销而非玩法协同。",                        // i18n-keep
		Monetization:  "抽奖池 + 联动限定收藏 + 月卡；用玩梗与情怀（联动 IP）驱动冲动付费，收藏完成度焦虑是付费杠杆。",                       // i18n-keep
		Fairness:      "PVE 单机向，付费加速；无玩家间数值对抗，公平性争议少。",                                             // i18n-keep
		WorthStealing: "「把数值增长叙事化」——Idle 数值反馈包装成探索/图鉴/文本彩蛋的复合奖励；IP 联动作为内容主轴的运营模式。",                 // i18n-keep
		Pitfalls:      "玩梗内容的新鲜度衰减快（文本幽默不可持续量产）；联动停更期数据断崖；战斗系统薄弱限制玩法纵深。",                           // i18n-keep
		Sources:       "公开来源：青瓷游戏官方公告与版本说明、公开玩家社区讨论。",                                              // i18n-keep
		AuthorId:      1, AuthorName: "spawn 策划组",                                                  // i18n-keep
	},
}

// SeedIfEmpty writes the first batch of breakdowns when the table is empty
// (idempotent: a non-empty table is skipped).
func (m *DesignModel) SeedIfEmpty() error {
	var count int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM design_breakdowns`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count design breakdowns: %w", err)
	}
	if count > 0 {
		return nil
	}
	for _, b := range seedDesignBreakdowns {
		if _, err := m.Create(b); err != nil {
			return fmt.Errorf("failed to write breakdown seed: %w", err)
		}
	}
	return nil
}
