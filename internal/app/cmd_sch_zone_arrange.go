package app

// cmd_sch_zone_arrange.go — `sch zone-arrange`:功能区两段布局的 CLI 入口。
//
//	phase A 区内收敛(sch_zone_follow.go,跟随规则 R1–R5)
//	phase B 区间求解(sch_zone_arrange.go,边归属 + 回退链 + 货架扫描)
//	验证        同一把尺(validatePartitions 本体)
//	输出        三态:pass / blocked(报出是谁、回退链每条边距离)
//
// 设计对齐 2026-08-16 演示页 v3(用户逐条裁定):A4-only、标签入框、卫星跟随锚件。
// 稳定性(用户确认):确定的元器件集合 → 每次同一解;区内小幅挪件不改变质心平局
// 就不改变输出 —— 位置只参与边归属与排序平局,不参与落位坐标。
//
// **--plan(默认)是纯规划,零改动。**数据流:
//	zones claims(成员单一事实来源)+ components.list(bbox+pins)+ 导线
//	→ buildSchClusters(L1 归属)→ zfGroup(类型化端子)→ planZoneFollow(收敛)
//	→ zonesArrange(落位)→ zaValidate → verdict。
//
// 标签入框是硬约束:导线读不到**直接报错**(不像 zone-plan 降级可见)——收敛规划
// 依赖端子归属,距离启发式在这里必错,静默降级会规划出把标签甩在框外的收敛。
//
// --apply 走 ADR-0003 舞步,J_USB 事故的两条断言是执行前后的硬门 ——
// 见 cmd_sch_zone_arrange_apply.go(断言①删除集=重建集、断言②曾连接 pin 仍连接)。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// zoneArrangeZoneOut 是一个区的规划输出。
type zoneArrangeZoneOut struct {
	Name string `json:"name"`
	// Origin = "auto":--auto-group 分出来的组,尚未登记;已登记的区不带此字段。
	// Core 是自动组的核心器件位号(散件组为空)。
	Origin string `json:"origin,omitempty"`
	Core   string `json:"core,omitempty"`
	Mode   string `json:"mode"`
	// RawW/H 是现状口径框(L1 全图元并集 + pad + 带),对照收敛效果。
	RawW   float64         `json:"rawW"`
	RawH   float64         `json:"rawH"`
	FrameW float64         `json:"frameW"`
	FrameH float64         `json:"frameH"`
	Home   [2]float64      `json:"home"`
	Groups []zfPlacedGroup `json:"groups"` // 区内局部坐标(说明带上沿为 y=0 基准之上)
	// Retained:本区没有采纳收敛(「不得变差」门拦下,原形保留)。**无 omitempty**
	// —— false 被抹掉的话读的人分不清「没回退」与「这版没这个字段」。
	Retained bool `json:"retained"`
	// RetainWhy 是回退理由(同一句话也在 Mode 尾巴上)。
	RetainWhy string `json:"retainWhy,omitempty"`
	// Content 是收敛后全图元并集(区内局部)—— 执行侧把局部坐标映射到落位框的
	// 绝对坐标要靠它:abs = rect.Min + (pad, noteBand+pad) + (local − Content.Min)。
	Content layoutBBox `json:"content"`
	// ContentOrigin 是从落位框左下角到 Content.Min 的偏移 (pad, 说明带+pad)
	// —— 预览宿主据此把 groups 画进框里,与 --apply 落位同一函数(zaContentOrigin)。
	ContentOrigin [2]float64 `json:"contentOrigin"`
	// Current 是本区现在在页面上的框(成员现状并集套同一个外框函数),
	// 预览里淡显现状、画出「从哪儿挪到哪儿」用。
	Current layoutBBox `json:"current"`
	// WireJoined:本区外围全靠保留的导线连到核心。登记成组时不记为「按标签连接」,
	// `sch check` 的 peripheral-not-direct 继续管它。
	WireJoined bool `json:"wireJoined,omitempty"`
}

// zoneArrangeOut 是 --json 的完整输出。
type zoneArrangeOut struct {
	UnitKeys map[string]string `json:"unitKeys,omitempty"` // primitive ID -> planner key
	Schema   string            `json:"schema"`
	// PageSemanticSha256 绑定规划所依据的那一份页面读数(见 sch_zone_arrange_preview.go);
	// --pins 与 --apply --plan 都必须与它一致。
	PageSemanticSha256 string `json:"pageSemanticSha256"`
	// WireRead 是导线读取通道:typed(schematic.wire.list,只读)或
	// debug-exec(旧连接器回退)。预览宿主只接受 typed。
	WireRead string `json:"wireRead,omitempty"`
	// Pins 是本次规划采用的固定区(区名 → 区框左下角)。
	Pins       map[string][2]float64 `json:"pins,omitempty"`
	Sheet      layoutBBox            `json:"sheet"`
	Keepout    *layoutBBox           `json:"keepout,omitempty"`
	Zones      []zoneArrangeZoneOut  `json:"zones"`
	Arrange    zaResult              `json:"arrange"`
	Validation *partitionValidation  `json:"validation,omitempty"`
	Verdict    string                `json:"verdict"` // pass | blocked
	// SheetAssumed:页上没有图框图元(sheet),按 A4-only 域界假定 1170×825 +
	// 标准图签角在规划。真机 2026-08-16:P3 的图框在一次连接器停摆期的 save 中
	// 丢失,而平台没有任何重建图框的 API(sheet 组件 uuid 为空,titleblock 写
	// 通道对无框页拒写)—— 唯一修复是**人工**在 EasyEDA UI 给该页重放图框。
	// 假定必须在输出里可见,不许静默。
	SheetAssumed bool `json:"sheetAssumed,omitempty"`
	// Unzoned 是本页上不属于任何已规划功能区的器件位号。--apply 的页级清扫会
	// 删掉整页导线再重连,而这些件的连线不在计划里 —— 有它们就拒绝落地
	// (2026-12-02 真机:P1 只有 1 区认领 4/17 件,落地后 +5V/GND 短路)。
	// 规划照出,预览宿主据此禁用「应用」并点名。
	Unzoned []string `json:"unzoned,omitempty"`
	// ApplyRefusal 是落地硬门(断言①:删除集=重建集、pin 级覆盖)对这份方案的
	// 预判:非空 = --apply 会在动画布之前以这句话拒绝(例如引脚经普通导线直连,
	// 重建指令盖不住)。纯算术,与 --apply 走同一个 zaaBuildExec;预览宿主据此
	// 提前禁用「应用」并说明原因,不必等人点了才知道。
	ApplyRefusal string `json:"applyRefusal,omitempty"`
	// Decoupled 是 --decouple-wires 下方案改用网络端口的直连网络(每只引脚一个
	// 同名端口)。落地后这些导线不再存在,连接关系不变。
	Decoupled []zaDecoupledNet `json:"decoupled,omitempty"`
	// KeptWires 是 --decouple-wires 下保留为导线的区内直连:所有引脚同在一个区,
	// 落位后按 wires 的折线(页面坐标)重画。
	KeptWires []zaKeptWire `json:"keptWires,omitempty"`
	// WireFallbacks 是本该保留、但在新位置画不通而改用端口的区内直连(也在
	// Decoupled 里),逐条带原因。
	WireFallbacks []zaWireFallback `json:"wireFallbacks,omitempty"`
	// Ties 是页上的短接符(两端都接着线的):落地不移动它,只在落位后把它的两端
	// 按各自的网络名接回,并核对引脚的连通分组与落地前一致。
	Ties []zaTieOut `json:"ties,omitempty"`
}

// zaUnzonedParts 列出场景里不在任何规划组中的器件位号(排序,纯函数)。
func zaUnzonedParts(zones []zoneArrangeZoneOut, comps []layoutComp) []string {
	planned := map[string]bool{}
	for _, z := range zones {
		for _, g := range z.Groups {
			planned[strings.ToUpper(g.Designator)] = true
		}
	}
	var out []string
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" {
			continue
		}
		if d := label(c); !planned[strings.ToUpper(d)] {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// zaUnzonedRefusal 是「页上有区外器件」的拒绝文案;没有则返回 nil。
func zaUnzonedRefusal(unzoned []string) error {
	if len(unzoned) == 0 {
		return nil
	}
	return fmt.Errorf("本页有 %d 个器件不属于任何功能区:%s —— 落地会清扫整页导线,这些件的连线不在计划里,拒绝执行,画布零改动。先把它们归入功能区(`sch zones set` / `sch group create`)再规划",
		len(unzoned), strings.Join(unzoned, " "))
}

// zoneArrangeRawFrame 是 phase A 的**现状口径框**尺寸(L1 全图元并集 + pad +
// 区名带 + 说明带)。与 zone-plan 第一遍的 partitionFirstPassRect 共用同一个函数
// 本体(partitionFrame*),同一份带高口径 —— 逐字段配对由 ruler 一致性测试钉住。
func zoneArrangeRawFrame(raw layoutBBox, opts partitionOpts, noteH float64) (w, h float64) {
	return partitionFrameSize(raw, opts.TitleBand, schZoneNoteBandHeight(opts.NoteBand, noteH))
}

// schSheetOrA4 返回活页图框 bbox;图框图元缺失时按 A4-only 域界假定(带标志)。
func schSheetOrA4(comps []layoutComp) (*layoutBBox, bool) {
	if s := sheetBBoxOf(comps); s != nil {
		return s, false
	}
	return &layoutBBox{MinX: 0, MinY: 0, MaxX: 1170, MaxY: 825}, true
}

// zfSideOf 判一支端子挂在器件本体的**哪一条边** —— phase A 收敛的入口判定。
//
// ── 口径:边界语义,不是「相对中心的位移分量谁大」(2026-08-20 真机定案)────────
//
// 首版判据是 `|dx| ≥ |dy|` —— marker 中心相对**本体中心**的主轴。它隐含假设
// 「本体近似方形」:只有方形本体上,「离中心的哪个分量大」才等价于「挂在哪条边」。
// 高瘦符号上这个假设系统性失效:ESP32-S3-WROOM-1 本体 71×421(41 脚全在左右两侧),
// marker 横向触达只有百来个单位,于是**贴在上下两端行引脚旁的 marker,|dy| 反而
// 大于 |dx|**,被判成 up/down —— 它们物理上就在左右两侧。判成 up/down 就进
// zfGenMultiPin 的垂直梯次(桩长逐支递增),真机 MCU_IO 那一区的框因此
// 449×737 → 244×863:宽收了 205,高涨了 126,直接越过可用高 765,phase B 当场
// 四条边全报「纸面放不下」。
//
// 边界语义问的是另一个问题:**marker 中心从本体 bbox 的哪条边探出去最多**。
//
//	outLeft = body.MinX − mcx   outRight = mcx − body.MaxX
//	outDown = body.MinY − mcy   outUp    = mcy − body.MaxY
//
// 取四者的 argmax。这个式子天然把本体的长宽比算了进去(高瘦本体的上下两条边
// 「远」,横向探出一点点就赢),而中心口径把长宽比丢了。marker 中心落在本体
// bbox 之内时四个量全为负,argmax 退化成「离哪条边最近」—— 同一个式子,不需要
// 特例分支。平局序 left < right < down < up(与首版一致:首版 `≥` 偏横向、
// dx==0 取 left)。
//
// 判定与实测口径的配对:落地/回退侧的 zfMeasureCluster 用 tidyStubDirection
// (pin → 标记锚的实测位移)定方向。两处判的是同一件事,必须给同一个答案 ——
// TestZfSideOf_AgreesWithMeasuredStubDirection 把这条钉住。
func zfSideOf(body, marker layoutBBox) string {
	mcx, mcy := bboxCenter(marker)
	return zfPointSideOf(body, mcx, mcy)
}

// zfPointSideOf 是同一条边界语义的**点版本**:一只引脚(或一个标记锚)从本体
// bbox 的哪条边探出去最多。zfSideOf 就是它在 marker 中心上的特化 —— 两处判的是
// 同一件事,必须是同一个函数本体(各写一份就是又造一把尺)。
//
// 引脚版是 phase A 端子朝向的**唯一真值来源**:引脚坐标是符号锁死的事实,而
// marker 位置只是上一轮布线的结果 —— 拿 marker 定朝向会让收敛跟着上一轮的残局
// 走(真机三轮不收敛的一半原因)。
func zfPointSideOf(body layoutBBox, px, py float64) string {
	best, bestOut := "left", body.MinX-px
	for _, c := range []struct {
		side string
		out  float64
	}{
		{"right", px - body.MaxX},
		{"down", body.MinY - py},
		{"up", py - body.MaxY},
	} {
		if c.out > bestOut {
			best, bestOut = c.side, c.out
		}
	}
	return best
}

// zfGroupFromCluster 把一个 L1 虚拟组折成 phase A 的类型化输入。
//
// ── 端子必须逐 **pin** 折,而且必须带上引脚坐标(2026-08-20 真机定案)────────────
//
// 首版逐 **marker** 折(c.Typed),只给类型/网名/挂侧,不给引脚位置。两处结构性
// 后果,真机 MCU_IO 连跑三轮都在同一处踩:
//
//	① **覆盖面**:cluster 的「专属 marker」规则不把共树 marker 算给本组
//	   (buildSchClusters ③:触到多个器件的导线连通块不属于任何一组),于是共树
//	   pin 在计划里根本没有端子 —— 而 --apply 是逐 pin 重建的(groupRebuildConnSpecs
//	   按活体网表出规格)。计划漏掉的那几只 pin 落地时走 autoconnect 自由评分,
//	   区框凭空胖一档,断言③ 只能如实报红。zfMeasureCluster 早就是逐 pin 折的
//	   (它的注释写着为什么),规划侧却没跟上。
//	② **朝向**:没有引脚坐标,zfGenPassive 只能**假定**两只脚在本体上下缘中线上,
//	   再按 R3 把 GND 派到下端。真机 C4/C6(rot 90,pin1=+3V3 在本体下方、
//	   pin2=GND 在本体上方)正好是反的 —— 计划把 GND 端子派给了物理上在**上面**
//	   的那只脚却给它 direction=down,把 +3V3 派给下面那只脚却给 direction=up,
//	   两根桩线双双钻进本体、当场合并 → **GND 整张网并进 +3V3**。页级网表一旦
//	   串,对账红 → 恢复段把全页 9 只地脚按自由评分重连 → 落地几何与计划无关,
//	   报文那句「计划未覆盖」其实是这条路径的产物。
//
// 所以:有实测几何(Measured,逐 pin 从活体折出)时一律按它折端子,引脚坐标折成
// **本体局部坐标**带进计划;挂侧改用引脚自己的边界语义(zfPointSideOf)。没有
// 实测(纯几何单测 / 老调用点)才退回逐 marker 的首版口径。
func zfGroupFromCluster(c schCluster, pinCount int, m *zfMeasured) zfGroup {
	g := zfGroup{
		Designator: c.Designator,
		BodyW:      c.Body.MaxX - c.Body.MinX,
		BodyH:      c.Body.MaxY - c.Body.MinY,
		MultiPin:   pinCount > 2,
	}
	if m != nil {
		// 逐 pin:落地会重建的端子集合 = 这一份(与 groupRebuildConnSpecs 同源)。
		for _, t := range m.Terms {
			g.Terms = append(g.Terms, zfTerm{Kind: t.Kind, Net: t.Net,
				Side:   zfPointSideOf(c.Body, t.PinX, t.PinY),
				PinX:   t.PinX - c.Body.MinX,
				PinY:   t.PinY - c.Body.MinY,
				HasPin: true})
		}
		return g
	}
	for _, tm := range c.Typed {
		var kind string
		switch tm.Kind {
		case "netport":
			kind = "netport"
		case "netflag", "netlabel":
			kind = "netflag"
		default:
			continue // part / wire 不是端子
		}
		g.Terms = append(g.Terms, zfTerm{Kind: kind, Net: tm.Net,
			W: tm.BBox.MaxX - tm.BBox.MinX, H: tm.BBox.MaxY - tm.BBox.MinY,
			Side: zfSideOf(c.Body, tm.BBox)})
	}
	return g
}

// zfMeasureCluster 折出一个组的**现状实测几何**(「不得变差」门回退原形的原料)。
//
// 端子逐 **pin** 折(不是逐 marker):断言①比的是「计划端子网名多重集 == 已连接
// pin 网名多重集」,只有从 pin 出发才保证多重集一致 —— 共树 pin 的 marker 归不到
// 本组(cluster 的「专属 marker」规则),逐 marker 折就会少端子,原形计划反而过不了
// 自己的门。方向/桩长由 tidyStubDirection 从 pin→标记锚的实测位移量出来,
// 与 move 内核的 preserve 策略同一口径。
//
// 返回 nil:本体 bbox 读不到(没有实测就没有原形可保)。
func zfMeasureCluster(c schCluster, part layoutComp, wires []schGroupWire, roots []int,
	markers []layoutComp) *zfMeasured {
	if part.BBox == nil {
		return nil
	}
	m := &zfMeasured{Body: *part.BBox, Box: c.Box}
	for _, p := range part.Pins {
		mk, hasM, onWire := tidyPinAttachment(p.X, p.Y, wires, roots, markers)
		if !onWire || !hasM {
			continue // 悬空 / 普通导线直连:重建不了,交给 --apply 的断言①原样拒
		}
		kind := "netflag"
		if mk.ComponentType == "netport" {
			kind = "netport"
		}
		dir, off := tidyStubDirection(p.X, p.Y, mk.X, mk.Y)
		m.Terms = append(m.Terms, zfPlacedTerm{Kind: kind, Net: mk.Net, Dir: dir,
			PinX: p.X, PinY: p.Y, Offset: off})
	}
	// 确定性:平台给的 pin 顺序不进判据。自上而下、左右次之、同点按网名。
	sort.SliceStable(m.Terms, func(i, j int) bool {
		a, b := m.Terms[i], m.Terms[j]
		if a.PinY != b.PinY {
			return a.PinY > b.PinY
		}
		if a.PinX != b.PinX {
			return a.PinX < b.PinX
		}
		return a.Net < b.Net
	})
	return m
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// zaScene 是规划所用的那一份场景快照。--apply 必须与规划共用同一快照
// (判定坐标 = 落地坐标定律):重新取数得到的场景可能已变,拿它执行等于
// 按另一张图落位。
type zaScene struct {
	units *zaUnits
	// 紧凑重排前的真实快照，检查实体直连时不得计入解耦生成的虚拟端子。
	source *zaInput
	comps  []layoutComp
	wires  []schGroupWire
	// ties are the page's short symbols with both pins connected, read from the
	// page as it is (sch_zone_arrange_ties.go); tieErr is why they cannot be
	// kept through an apply.
	ties   []zaTie
	tieErr error
	// placed: short symbols the plan places with a group (primitive id →
	// stand-in designator); comps presents them as parts.
	placed map[string]string
	// execs 是落地指令;planned 是按它算出的落位后页面(只在有保留导线时填)。
	execs   []zaaMemberExec
	planned *zaPlannedScene
}

// computeZoneArrange 取真机数据 → 两段规划。纯读,零改动。
func computeZoneArrange(cfg *appConfig, window, docUUID string, opts partitionOpts, pinReq *zoneArrangePins, auto zaAutoReq, mode zaDecoupleMode) (*zoneArrangeOut, *zaScene, error) {
	zones, project, err := loadSchZoneModules(cfg, window, docUUID)
	if err != nil && !auto.On {
		return nil, nil, err
	}
	if err != nil {
		zones = nil // 自动分组不依赖认领表:读不到就当本页没有登记的区
	}
	if len(zones) == 0 && !auto.On {
		return nil, nil, fmt.Errorf("%q 这一页既没有虚拟组也没有 zone 认领 —— 用 `sch block-apply` 落块,或手工 `sch group create` / `sch zones set`", project)
	}
	if err := ensureActiveDoc(cfg, window); err != nil {
		return nil, nil, fmt.Errorf("zone-arrange: restore pinned page %s: %w", docUUID, err)
	}
	res, err := requestAutolayoutAction(cfg, "schematic.components.list", window,
		map[string]any{"includeBBox": true, "includePins": true, "includePinNets": false}, docUUID, "read zone-arrange geometry")
	if err != nil {
		return nil, nil, err
	}
	comps, perr := parseLayoutComps(res.Result)
	if perr != nil {
		return nil, nil, perr
	}
	// 标签入框是硬约束:导线是端子归属的唯一可靠来源,读不到就不规划。
	wires, wireRead, werr := fetchSchWirePolylinesSourced(cfg, window, docUUID)
	if werr != nil {
		return nil, nil, fmt.Errorf("zone-arrange 需要导线数据做端子归属(标签入框是硬约束,距离启发式必错):%w", werr)
	}
	// **收紧必须把区名带 + 说明带一起算进去,收紧完再画框**(用户裁定 2026-08-20)。
	// 此前 phase A 用的是常量 `opts.NoteBand`,而 zone-plan 侧的带高按**已登记说明
	// 的实际渲染高度**算 —— 两套带账。按常量带收紧出来的框,画完再放 note 就装不下,
	// 说明探出框外(9ee3e13 自己挂的那笔账)。尺寸只由内容+字号推导,与落点无关。
	noteSizes := zoneNoteSizes(zones, fetchZoneNoteTexts(cfg, window, docUUID, zones))
	return planZoneArrangeInput(zaInput{project: project, zones: zones, comps: comps, wires: wires, wireRead: wireRead, noteSizes: noteSizes,
		nets: zaNetSource{
			project: func() (map[string]bool, bool) {
				nets, nerr := readProjectNetNames(cfg, window)
				return nets, nerr == nil
			},
			pinNet: func() (map[string]string, bool) {
				live, _, nerr := readLiveNets(cfg, window)
				if nerr != nil {
					return nil, false
				}
				out := map[string]string{}
				for net, pins := range live {
					for ref := range pins {
						out[strings.ToUpper(strings.Replace(ref, ".", ":", 1))] = net
					}
				}
				return out, true
			},
		}}, opts, pinReq, auto, mode)
}

// zaDecoupleMode 是直连导线(树上没有标记)在规划里的处理方式。
type zaDecoupleMode int

const (
	zaDecoupleNone      zaDecoupleMode = iota // 不处理:有直连线就拒绝落地
	zaDecoupleCrossZone                       // --decouple-wires:跨区的改端口,区内的保留为导线
	zaDecoupleAll                             // --decouple-all-wires:全部改端口
)

func zaDecoupleModeOf(crossZone, all bool) zaDecoupleMode {
	switch {
	case all:
		return zaDecoupleAll
	case crossZone:
		return zaDecoupleCrossZone
	}
	return zaDecoupleNone
}

// zaInput is everything a plan is computed from: one page as it was read (from
// the live editor, or from a scene file) and how to answer the two net questions
// decoupling asks. Planning itself touches nothing else.
type zaInput struct {
	project   string
	zones     map[string]*schZoneClaim
	comps     []layoutComp
	wires     []schGroupWire
	wireRead  string
	noteSizes map[string]zoneNoteSize
	nets      zaNetSource
}

// planZoneArrangeInput 是规划本身:输入一页的读数,输出两段规划。不读不写任何东西。
func planZoneArrangeInput(in zaInput, opts partitionOpts, pinReq *zoneArrangePins, auto zaAutoReq, mode zaDecoupleMode) (*zoneArrangeOut, *zaScene, error) {
	units := zaIndexUnits(in.comps)
	hash := zoneArrangeSceneHash(in.zones, in.comps, in.wires, in.noteSizes)
	if units != nil {
		units.prepare(&in)
	}
	decouple := mode != zaDecoupleNone
	zones, comps, wires, wireRead, noteSizes, project := in.zones, in.comps, in.wires, in.wireRead, in.noteSizes, in.project
	var err error
	// 页面版本只看页面读数与**已登记**的认领;自动分组是规划的产物,不进哈希。
	var autoMeta map[string]zaGroupMeta
	if auto.On {
		if auto.Groups != nil && auto.Groups.PageSemanticSha256 != hash {
			return nil, nil, fmt.Errorf("页面在修改分组之后被改动过(pageSemanticSha256 %s ≠ 当前 %s)—— 重新规划后再改分组",
				shortHash(auto.Groups.PageSemanticSha256), shortHash(hash))
		}
		if zones, autoMeta, err = zaAutoGroup(zones, comps, wires, auto.Groups); err != nil {
			return nil, nil, err
		}
		if len(zones) == 0 {
			return nil, nil, fmt.Errorf("%q 这一页没有器件可分组", project)
		}
	}
	// 解耦在分组之后:直连是归属的最强依据,分组看真实导线;规划看解耦后的场景。
	realComps, realWires, realZones := comps, wires, zones
	// plan 规划一遍。placeShorts:两端都接着线的短接符跟着与它相连的那个区一起摆
	// (区成员只在本次规划里加,不写回);否则它留在原位,落位后原地接回。
	// kept 是本遍保留为导线的区内直连树。
	planOnce := func(placeShorts bool, kept []zaKeptWire) (*zoneArrangeOut, *zaScene, error) {
		comps, wires, zones := realComps, realWires, realZones
		var decoupled []zaDecoupledNet
		var placedShorts map[string]string
		if placeShorts {
			zones, placedShorts = zaPlaceShorts(zones, comps, wires)
			comps = zaShortsAsParts(comps, placedShorts)
		}
		if decouple {
			keep := map[string]bool{}
			for _, k := range kept {
				keep[zaWireTreeKey(k.Pins)] = true
			}
			comps, wires, decoupled = zaDecoupleWiresExcept(comps, wires, in.nets, keep)
		}
		pins, err := checkZoneArrangePins(pinReq, hash, zones)
		if err != nil {
			return nil, nil, err
		}
		out, perr := planZoneArrangeSceneKept(zones, comps, wires, noteSizes, opts, pins, zaKeptPins(kept))
		if perr != nil {
			return nil, nil, perr
		}
		if auto.On {
			out.PageSemanticSha256 = hash
			for i := range out.Zones {
				if m, ok := autoMeta[out.Zones[i].Name]; ok {
					out.Zones[i].Origin, out.Zones[i].Core = zaOriginAuto, m.Core
				}
			}
		}
		out.WireRead = wireRead
		out.Decoupled = decoupled
		out.KeptWires = kept
		if units != nil {
			out.UnitKeys = units.ids
			out.PageSemanticSha256 = hash
		}
		scene := &zaScene{units: units, comps: comps, wires: wires, source: &in}
		scene.placed = placedShorts
		scene.ties, scene.tieErr = zaShortTies(realComps, realWires, decoupled)
		for _, t := range scene.ties {
			out.Ties = append(out.Ties, zaTieOut{Nets: [2]string{t.Pins[0].Net, t.Pins[1].Net},
				At: [2]float64{(t.Pins[0].X + t.Pins[1].X) / 2, (t.Pins[0].Y + t.Pins[1].Y) / 2}, Part: placedShorts[t.ID]})
		}
		if out.Verdict == "pass" {
			execs, _, gerr := zaaBuildExec(out, scene, opts)
			if gerr != nil {
				out.ApplyRefusal = gerr.Error()
			} else if scene.tieErr != nil {
				out.ApplyRefusal = scene.tieErr.Error()
			}
			scene.execs = execs
		}
		return out, scene, nil
	}
	// 区内直连先全部保留;落位后画不通的逐棵改用端口,重新规划,直到剩下的都画得通。
	var keepable []zaKeptWire
	if mode == zaDecoupleCrossZone {
		keepable = zaZoneWireTrees(realZones, realComps, realWires)
	}
	plan := func(placeShorts bool) (*zoneArrangeOut, *zaScene, error) {
		kept := append([]zaKeptWire(nil), keepable...)
		var fell []zaWireFallback
		for {
			out, scene, err := planOnce(placeShorts, kept)
			if err != nil {
				return nil, nil, err
			}
			out.WireFallbacks = fell
			if out.Verdict != "pass" || out.ApplyRefusal != "" || len(kept) == 0 {
				return out, scene, nil
			}
			planned, perr := zaPlanScene(scene, scene.execs)
			if perr != nil {
				out.ApplyRefusal = perr.Error()
				return out, scene, nil
			}
			drawn, bad, why := zaDrawKeptWires(out, planned, kept, opts)
			if bad < 0 {
				out.KeptWires, scene.planned = drawn, planned
				zaMarkWireJoined(out, scene)
				return out, scene, nil
			}
			fell = append(fell, zaWireFallback{Net: kept[bad].Net, Zone: kept[bad].Zone, Pins: kept[bad].Pins, Reason: why})
			kept = append(append([]zaKeptWire(nil), kept[:bad]...), kept[bad+1:]...)
		}
	}
	out, scene, err := plan(true)
	if err != nil {
		return nil, nil, err
	}
	// 短接符随区摆放后整页排不下,而它留在原位时排得下:退回留在原位,并说明。
	if out.Verdict != "pass" && len(scene.placed) > 0 {
		if kept, keptScene, kerr := plan(false); kerr == nil && kept.Verdict == "pass" {
			for i := range kept.Ties {
				kept.Ties[i].Why = "随所在的组摆放后整页排不下"
			}
			out, scene = kept, keptScene
		}
	}
	// 保留完整的试布结果与普通导线回退原因，同时阻止丢失带标记的实体直连。
	if out.Verdict == "pass" && out.ApplyRefusal == "" {
		if err := zaaGateMarkedTrees(out, scene); err != nil {
			out.ApplyRefusal = err.Error()
		}
	}
	return out, scene, nil
}

// planZoneArrangeScene 是 zone-arrange 规划的**纯函数核心**:一份场景快照
// (器件 + 导线 + 认领表 + 说明带高)进,两段规划出。I/O 全部留在 computeZoneArrange
// 里 —— 这样「计划覆盖了哪些 pin」这类判据可以在离线 fixture 上机械验收,
// 不必开着 EasyEDA 才敢改规划器。
func planZoneArrangeScene(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	noteSizes map[string]zoneNoteSize, opts partitionOpts) (*zoneArrangeOut, error) {
	return planZoneArrangeScenePinned(zones, comps, wires, noteSizes, opts, nil)
}

// planZoneArrangeScenePinned 同上,另带人在预览里固定的区(区名 → 区框左下角)。
// 固定只作用于 phase B;phase A 的区形状与固定与否无关。
func planZoneArrangeScenePinned(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	noteSizes map[string]zoneNoteSize, opts partitionOpts, pins map[string][2]float64) (*zoneArrangeOut, error) {
	return planZoneArrangeSceneKept(zones, comps, wires, noteSizes, opts, pins, nil)
}

// planZoneArrangeSceneKept 同上,另带保留为导线的引脚("位号:脚" 大写 → 导线树的键)。
func planZoneArrangeSceneKept(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	noteSizes map[string]zoneNoteSize, opts partitionOpts, pins map[string][2]float64, kept map[string]string) (*zoneArrangeOut, error) {

	sheet, sheetAssumed := schSheetOrA4(comps)
	keepout, _ := titleBlockKeepout(sheet)
	clusters, _ := buildSchClusters(comps, wires)
	byDesig := map[string]schCluster{}
	for _, c := range clusters {
		byDesig[strings.ToUpper(c.Designator)] = c
	}
	pinCount := map[string]int{}
	// partOf / roots / markers 是「不得变差」门回退原形时的实测原料
	// (zfMeasureCluster):逐 pin 折现状端子要它们。
	partOf := map[string]layoutComp{}
	var markers []layoutComp
	for _, c := range comps {
		if c.ComponentType == "part" {
			pinCount[strings.ToUpper(label(c))] = len(c.Pins)
			if zaIsShortPart(label(c)) {
				// 短接符按多脚件规划:保持原姿态、端子顺两只脚朝外(左右),不走
				// 两脚无源件的「一律转竖」。
				pinCount[strings.ToUpper(label(c))] = 3
			}
			partOf[strings.ToUpper(label(c))] = c
		}
		if isSchMarker(c.ComponentType) {
			markers = append(markers, c)
		}
	}
	roots := tidyWireRoots(wires)

	names := make([]string, 0, len(zones))
	for n := range zones {
		names = append(names, n)
	}
	sort.Strings(names)

	out := &zoneArrangeOut{Schema: zoneArrangeSchema, PageSemanticSha256: zoneArrangeSceneHash(zones, comps, wires, noteSizes),
		Sheet: *sheet, Keepout: keepout, SheetAssumed: sheetAssumed}
	if len(pins) > 0 {
		out.Pins = pins
	}
	var zaZones []zaZone
	// replan 记下每个区换形重排所需的输入(见下方「整页适配」)。
	type zaReplan struct {
		groups []zfGroup
		zopts  partitionOpts
	}
	var replan []zaReplan
	dom := zfDomainFor(*sheet, keepout, opts)
	for _, name := range names {
		zc := zones[name]
		if zc == nil {
			continue
		}
		var groups []zfGroup
		var raw layoutBBox
		hasRaw := false
		for _, d := range zc.Parts {
			c, ok := byDesig[strings.ToUpper(d)]
			if !ok {
				continue
			}
			// 实测先算:它既是「不得变差」门的回退原料,**也是计划端子的来源**
			// (逐 pin + 引脚坐标)—— 顺序反了就等于又回到逐 marker 的首版口径。
			measured := zfMeasureCluster(c, partOf[strings.ToUpper(d)], wires, roots, markers)
			g := zfGroupFromCluster(c, pinCount[strings.ToUpper(d)], measured)
			g.Measured = measured
			if len(kept) > 0 {
				for _, p := range partOf[strings.ToUpper(d)].Pins {
					if tree := kept[strings.ToUpper(d+":"+p.Number)]; tree != "" {
						g.Wired = append(g.Wired, zfTerm{Net: tree, Side: zaPinOutward(c.Body, p),
							PinX: p.X - c.Body.MinX, PinY: p.Y - c.Body.MinY, HasPin: true})
					}
				}
			}
			groups = append(groups, g)
			zfGrow(&raw, &hasRaw, c.Box)
		}
		if len(groups) == 0 {
			continue
		}
		// 本区的**有效带高**:有登记说明就按它的渲染高度,没有就用默认带。
		// planZoneFollow 收敛后的框(FrameW/FrameH)与这里的现状框(rawW/rawH)
		// 都走同一个 partitionFrame* 本体,zone-plan 的第一遍框也是它 —— 一把尺。
		zopts := opts
		zopts.NoteBand = schZoneNoteBandHeight(opts.NoteBand, noteSizes[name].H)
		// **「不得变差」门**(2026-08-20 真机):收敛在大符号单件组上是负优化 ——
		// esp32s3_wroom1_module 433×541 → 244×767,宽收了 189 而高涨了 226,
		// 越过可用高 765 → phase B blocked,而不收敛本来排得下。门按**可排布性**
		// (不是面积)逐区判:原形可排而收敛不可排就保留原形,理由挂进 Mode。
		//
		// **域是 phase A 的输入,不只是门的输入**(2026-08-20 第二笔真机取证):
		// 收敛给一个区选形状时也要看空地长什么样 —— 域盲的 argmin max(w,h) 会把
		// 5 个小无源件排成只进得了左通道的柱子,跟主控区抢同一条道。zfDomainFor
		// 是与 phase B(newZaSearch)同源的那一份域,选形与门共用它。
		plan, ferr := planZoneFollowGated(name, groups, zopts, dom)
		if ferr != nil {
			// 失败也要带出**这一区的端子明细**:phase A 一挂就只剩一行错误、
			// `--json` 连 JSON 都不出(2026-08-26 实测:照着那一行反复试了 4 轮
			// 也定位不到是哪支端子、走的哪条支路)。err 里挂上诊断,调用方
			// (--json)照常序列化,人也能一眼看到每支端子的 kind/net/side/pin。
			return nil, &zoneArrangePhaseAError{Zone: name, Err: ferr,
				Groups: zaDiagGroups(groups)}
		}
		rawW, rawH := zoneArrangeRawFrame(raw, opts, noteSizes[name].H)
		home := [2]float64{(raw.MinX + raw.MaxX) / 2, (raw.MinY + raw.MaxY) / 2}
		zout := zoneArrangeZoneOut{
			Name: name, Mode: plan.Mode, RawW: rawW, RawH: rawH,
			FrameW: plan.FrameW, FrameH: plan.FrameH, Home: home, Groups: plan.Groups,
			Content: plan.Content, Retained: plan.Retained, RetainWhy: plan.RetainWhy,
			Current: partitionFrameRect(raw, opts.TitleBand, zopts.NoteBand),
		}
		zout.ContentOrigin = zaContentOrigin(zout, opts.TitleBand)
		out.Zones = append(out.Zones, zout)
		zz := zaZone{Name: name, W: plan.FrameW, H: plan.FrameH, Home: home}
		if xy, ok := pins[name]; ok {
			xy := xy
			zz.Pin = &xy
		}
		zaZones = append(zaZones, zz)
		replan = append(replan, zaReplan{groups: groups, zopts: zopts})
	}
	if len(zaZones) == 0 {
		return nil, fmt.Errorf("no zone resolved any parts on this page — 认领的件不在本页(place / `doc switch`)")
	}
	out.Unzoned = zaUnzonedParts(out.Zones, comps)
	out.Arrange = zonesArrange(zaZones, *sheet, keepout, opts)
	// ── 整页适配:各区的首选形态合在一起排不下时,换更紧凑的形态重试 ──────────
	// 选形逐区看空页;这里补上「几个区一起看」。从框最大的区开始,按面积从小到大
	// 逐个试它的备选形态,第一个让整页排得下的即采纳;都不行就让它停在最紧凑的
	// 那个,再换下一个区。全部试完仍排不下 → 恢复首选形态,如实报 blocked。
	if !out.Arrange.OK && len(zaZones) > 1 {
		order := make([]int, len(zaZones))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool {
			return zaZones[order[a]].W*zaZones[order[a]].H > zaZones[order[b]].W*zaZones[order[b]].H
		})
		tryZones := append([]zaZone(nil), zaZones...)
		tryOut := append([]zoneArrangeZoneOut(nil), out.Zones...)
		apply := func(i int, plan zfZonePlan) {
			z := tryOut[i]
			z.Mode, z.FrameW, z.FrameH, z.Groups, z.Content = plan.Mode, plan.FrameW, plan.FrameH, plan.Groups, plan.Content
			z.Retained, z.RetainWhy = false, ""
			z.ContentOrigin = zaContentOrigin(z, opts.TitleBand)
			tryOut[i] = z
			tryZones[i].W, tryZones[i].H = plan.FrameW, plan.FrameH
		}
	search:
		for _, i := range order {
			var smallest *zfZonePlan
			for alt := 1; ; alt++ {
				plan, ok, aerr := planZoneFollowAlt(tryZones[i].Name, replan[i].groups, replan[i].zopts, dom, alt)
				if aerr != nil || !ok {
					break
				}
				if alt == 1 {
					p := plan
					smallest = &p
				}
				keepZ, keepO := tryZones[i], tryOut[i]
				apply(i, plan)
				if res := zonesArrange(tryZones, *sheet, keepout, opts); res.OK {
					out.Zones, out.Arrange = tryOut, res
					break search
				}
				tryZones[i], tryOut[i] = keepZ, keepO
			}
			if smallest != nil && smallest.FrameW*smallest.FrameH < tryZones[i].W*tryZones[i].H {
				apply(i, *smallest)
			}
		}
	}
	if out.Arrange.OK {
		v := zaValidate(out.Arrange, *sheet, keepout, opts)
		out.Validation = &v
		out.Verdict = "pass"
		if v.SheetOverflow != 0 || v.PartitionOverlap != 0 || v.TitleBlockHits != 0 || v.SheetMarginHits != 0 {
			// 结构上不该发生(求解器与验证器同口径);真发生 = 求解器缺陷,如实报。
			out.Verdict = "blocked"
		}
	} else {
		out.Verdict = "blocked"
	}
	return out, nil
}

func renderZoneArrange(out *zoneArrangeOut, w io.Writer) {
	if out.SheetAssumed {
		fmt.Fprintf(w, "⚠ 本页没有图框图元 —— 按 A4-only 域界假定 1170×825 + 标准图签角规划;图框需人工在 EasyEDA UI 重放(平台无重建 API)\n")
	}
	if err := zaUnzonedRefusal(out.Unzoned); err != nil {
		fmt.Fprintf(w, "⚠ %v\n", err)
	}
	for _, t := range out.Ties {
		how := "留在原位,落位后接回两端"
		if t.Why != "" {
			how += "(" + t.Why + ")"
		}
		if t.Part != "" {
			how = "随所在的区一起摆放(方案里记作 " + t.Part + ")"
		}
		fmt.Fprintf(w, "短接符 (%.0f,%.0f) 连接 %s 与 %s:%s\n", t.At[0], t.At[1], t.Nets[0], t.Nets[1], how)
	}
	for _, d := range out.Decoupled {
		gen := ""
		if d.Generated {
			gen = "(原导线没有网络名,自动命名)"
		}
		if len(d.Aliases) > 0 {
			gen += fmt.Sprintf("(导线上另写有 %s,网表以 %s 为准)", strings.Join(d.Aliases, "、"), d.Net)
		}
		fmt.Fprintf(w, "直连线 %s%s 改用网络端口:%s\n", d.Net, gen, strings.Join(d.Pins, " "))
	}
	for _, k := range out.KeptWires {
		fmt.Fprintf(w, "区内直连 %s 保留为导线(区 %s)\n", strings.Join(k.Pins, "–"), k.Zone)
	}
	for _, f := range out.WireFallbacks {
		fmt.Fprintf(w, "⚠ 区内直连 %s(区 %s)在新位置画不通,改用网络端口:%s\n", strings.Join(f.Pins, "–"), f.Zone, f.Reason)
	}
	fmt.Fprintf(w, "phase A 区内收敛(跟随规则 R1-R5;**域感知选形**:候选先比可排布档位、再比「几条通道装得下」,平局才回到原有紧凑序;「不得变差」门:收敛使本区排不下就保留原形)\n")
	for _, z := range out.Zones {
		mark := " " // 回退必须一眼可见,不许只藏在 Mode 的长句里
		if z.Retained {
			mark = "↩"
		}
		fmt.Fprintf(w, " %s%-8s %-42s 框 %.0f×%.0f → %.0f×%.0f\n",
			mark, z.Name, z.Mode, z.RawW, z.RawH, z.FrameW, z.FrameH)
	}
	if !out.Arrange.OK {
		how := "回退链 + 多层货架已试尽"
		if out.Arrange.Exhausted {
			how = "搜索预算耗尽(未证明无解,但本域界内没搜到)"
		}
		fmt.Fprintf(w, "phase B 落位:blocked —— %s 无处可放,%s:%s\n",
			out.Arrange.Blocked, how, out.Arrange.Tried)
		fmt.Fprintf(w, "verdict: blocked(出路:进一步收敛该区,或 `sch page-new` 拆页 —— A4-only,不建议换纸)\n")
		return
	}
	fmt.Fprintf(w, "phase B 落位(边归属 → 回退链 → 多层货架装箱 + 回溯)\n")
	for _, p := range out.Arrange.Placed {
		fb := ""
		if p.Edge == zaPinnedEdge {
			fmt.Fprintf(w, "  %-8s 固定(预览中拖放)       框 [%.0f,%.0f → %.0f,%.0f]\n",
				p.Name, p.Rect.MinX, p.Rect.MinY, p.Rect.MaxX, p.Rect.MaxY)
			continue
		}
		if p.Edge != p.Chain[0] {
			fb = fmt.Sprintf("(回退,首选 %s)", p.Chain[0])
		}
		if p.Shelf > 0 {
			fb += fmt.Sprintf("(第%d层货架)", p.Shelf+1)
		}
		fmt.Fprintf(w, "  %-8s %s%-18s steps %-4d 框 [%.0f,%.0f → %.0f,%.0f]\n",
			p.Name, p.Edge, fb, p.Steps, p.Rect.MinX, p.Rect.MinY, p.Rect.MaxX, p.Rect.MaxY)
	}
	if out.Validation != nil {
		fmt.Fprintf(w, "validation: sheetOverflow=%d partitionOverlap=%d titleBlockHits=%d sheetMarginHits=%d\n",
			out.Validation.SheetOverflow, out.Validation.PartitionOverlap,
			out.Validation.TitleBlockHits, out.Validation.SheetMarginHits)
	}
	fmt.Fprintf(w, "verdict: %s\n", out.Verdict)
}

// registerZoneArrangeAutoGroups 把刚落地的方案里的自动分组登记为本页的虚拟组,
// 并把落地过的组记为按标签连接(Group.LabelJoined)。
func registerZoneArrangeAutoGroups(cfg *appConfig, win, docUUID string, out *zoneArrangeOut, stdout io.Writer) error {
	project, err := resolveStageProject(cfg, win)
	if err != nil {
		return err
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		return err
	}
	names := zaRegisterAutoGroups(st, docUUID, out)
	if err := savePcbStageState(st); err != nil {
		return err
	}
	if len(names) > 0 {
		fmt.Fprintf(stdout, "已登记 %d 个自动分组为功能区:%s\n", len(names), strings.Join(names, " "))
	}
	return nil
}

// zaApplyCommand is the exact `--apply --plan` command for a plan written with
// these planning flags, so the reader copies it instead of rebuilding it.
func zaApplyCommand(autoGroup bool, mode zaDecoupleMode, groupsPath, planPath string) string {
	parts := []string{"easyeda sch zone-arrange"}
	if autoGroup {
		parts = append(parts, "--auto-group")
	}
	switch mode {
	case zaDecoupleCrossZone:
		parts = append(parts, "--decouple-wires")
	case zaDecoupleAll:
		parts = append(parts, "--decouple-all-wires")
	}
	if groupsPath != "" {
		parts = append(parts, "--groups", groupsPath)
	}
	parts = append(parts, "--apply", "--plan", planPath)
	return strings.Join(parts, " ")
}

// writeZoneArrangePlan writes the plan exactly as `--json` prints it, so the
// file is the `--apply --plan` input without the caller copying JSON around
// (EdaDesk's built-in agent cannot redirect stdout into a file).
func writeZoneArrangePlan(path string, out *zoneArrangeOut) error {
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("zone-arrange --out: %w", err)
	}
	return nil
}

// newSchZoneArrangeCmd 注册 `sch zone-arrange`。
func newSchZoneArrangeCmd(cfg *appConfig, window *string, stdout, stderr io.Writer) *cobra.Command {
	var asJSON, apply, progressJSON bool
	var pinsPath, planPath, groupsPath, scenePath, outPath string
	var autoGroup, decouple, decoupleAll bool
	var margin, gutter, titleBand float64
	c := &cobra.Command{
		Use:   "zone-arrange",
		Short: "Two-phase deterministic zone layout plan: intra-zone compaction (R1-R5) + edge-affinity multi-shelf packing (A4-only, no mutation)",
		Long: `Plan the whole-page functional-zone layout deterministically — same input, ONE output:

  phase A  区内收敛:卫星无源件竖放平行跟随锚件(R1-R5;GND 下/电源上是推论不是查表)
           带**「不得变差」门**:收敛后的框若在本页(A4 域界 + 图签 keep-out)
           不再有落点,就保留原形(行首 ↩,理由挂在 mode / JSON retainWhy)
  phase B  区间求解:边归属(质心回退+回退链)→ 每条边可开多层货架(第二列/第二行)
           → 放不下就回溯换上一个区的候选(确定性 DFS,5 格律,无随机)
  验证     复用 zone-plan 的 validatePartitions(同一把尺)
  输出     三态:pass / blocked(报出是谁、每条边卡在谁身上)—— 永不「大概摆一下」

A4-only:装不下的出路是收敛或 ` + "`sch page-new`" + ` 拆页,不建议换纸。
默认 dry-run 纯规划零改动;--apply 走 ADR-0004 move 内核落地(页级 sweep →
落位重连 → 电气对账,失败自动恢复,救不回的 pin 以 REF→期望网清单退出)。`,
		Example: `  easyeda sch zone-arrange --project ceshi --doc P3_USB_DEBUG --json
  easyeda sch zone-arrange --auto-group --decouple-wires --out zone-plan.json             # 原理图收尾:规划写文件
  easyeda sch zone-arrange --auto-group --decouple-wires --apply --plan zone-plan.json    # 按审阅过的方案落地
  easyeda sch zone-arrange --scene scene.json --auto-group --decouple-wires --json   # 离线,不连 daemon`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// ADR-0004 Decision 4(dry-run 纯计算铁律)在此仍**有意不接**
			// setDispatchDryRun:导线读已有 typed 只读动作 schematic.wire.list,
			// 但旧连接器仍回退到 debug.exec_js(catalog 上 Mutates=true),接了会把
			// 旧连接器上的规划直接打死。输出的 wireRead 如实标明走的哪条通道,
			// 需要纯只读的宿主(EdaDesk 预览)只接受 typed。
			if planPath != "" && !apply {
				return fmt.Errorf("--plan 只用于 --apply(按预览过的方案落地)")
			}
			if outPath != "" && apply {
				return fmt.Errorf("--out 只用于规划(写出方案文件给 --apply --plan 用),不能与 --apply 同用")
			}
			if groupsPath != "" && !autoGroup {
				return fmt.Errorf("--groups 只与 --auto-group 同用")
			}
			if planPath != "" && pinsPath != "" {
				return fmt.Errorf("--plan 自带固定区,不能再给 --pins")
			}
			if scenePath != "" && (apply || planPath != "") {
				return fmt.Errorf("--scene 只做离线规划,不能与 --apply / --plan 同用(场景文件不是画布,没有可落地的对象)")
			}
			if scenePath != "" && !autoGroup {
				return fmt.Errorf("--scene 要同时带 --auto-group(场景文件不带已登记的功能区)")
			}
			opts := partitionOptsFrom(margin, gutter, titleBand)
			if scenePath != "" {
				// 离线:只读场景文件,不连 daemon,不看也不碰画布。
				in, err := readZoneArrangeScene(scenePath)
				if err != nil {
					return err
				}
				var pinReq *zoneArrangePins
				if pinsPath != "" {
					if pinReq, err = readZoneArrangePins(pinsPath); err != nil {
						return err
					}
				}
				auto := zaAutoReq{On: true}
				if groupsPath != "" {
					if auto.Groups, err = readZoneArrangeGroups(groupsPath); err != nil {
						return err
					}
				}
				out, _, err := planZoneArrangeInput(in, opts, pinReq, auto, zaDecoupleModeOf(decouple, decoupleAll))
				if err != nil {
					var pa *zoneArrangePhaseAError
					if errors.As(err, &pa) && asJSON {
						if werr := pa.writeJSON(stdout); werr != nil {
							return werr
						}
						return fmt.Errorf("%v", pa)
					}
					return err
				}
				if outPath != "" {
					if err := writeZoneArrangePlan(outPath, out); err != nil {
						return err
					}
				}
				if asJSON && outPath == "" {
					enc := json.NewEncoder(stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(out)
				}
				renderZoneArrange(out, stdout)
				if outPath != "" {
					fmt.Fprintf(stdout, "方案已写入 %s(离线场景方案,不能直接 --apply)\n", outPath)
				}
				if out.Verdict != "pass" {
					return fmt.Errorf("zone-arrange: %s", out.Verdict)
				}
				return nil
			}
			pinnedCfg, win, docUUID, err := pinZonePage(cfg, *window)
			if err != nil {
				return err
			}
			var pinReq *zoneArrangePins
			var previewed *zoneArrangeOut
			if pinsPath != "" {
				if pinReq, err = readZoneArrangePins(pinsPath); err != nil {
					return err
				}
			}
			auto := zaAutoReq{On: autoGroup}
			if groupsPath != "" {
				if auto.Groups, err = readZoneArrangeGroups(groupsPath); err != nil {
					return err
				}
			}
			if planPath != "" {
				if previewed, err = readZoneArrangePlan(planPath); err != nil {
					return err
				}
				for _, z := range previewed.Zones {
					if z.Origin == zaOriginAuto && !autoGroup {
						return fmt.Errorf("--plan 含自动分组 %q:落地时要同时带 --auto-group(以及规划时用的 --groups)—— 未改动画布", z.Name)
					}
				}
				if len(previewed.Decoupled)+len(previewed.KeptWires) > 0 && !decouple && !decoupleAll {
					return fmt.Errorf("--plan 处理了直连线:落地时要同时带规划时的 --decouple-wires(或 --decouple-all-wires)—— 未改动画布")
				}
				pinReq = pinsOfPlan(previewed)
			}
			out, scene, err := computeZoneArrange(pinnedCfg, win, docUUID, opts, pinReq, auto, zaDecoupleModeOf(decouple, decoupleAll))
			if err != nil {
				// phase A 失败也要给得出诊断:`--json` 承诺机器可读,失败路径
				// 尤其需要(成功时人还能看输出,失败时人只有这一份)。
				var pa *zoneArrangePhaseAError
				if errors.As(err, &pa) {
					if asJSON && !apply {
						if werr := pa.writeJSON(stdout); werr != nil {
							return werr
						}
						return fmt.Errorf("%v", pa)
					}
					zaDiagText(stderr, pa)
				}
				return err
			}
			if outPath != "" {
				if err := writeZoneArrangePlan(outPath, out); err != nil {
					return err
				}
			}
			if asJSON && !apply && outPath == "" {
				enc := json.NewEncoder(stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(out)
			}
			renderZoneArrange(out, stdout)
			if outPath != "" {
				fmt.Fprintf(stdout, "方案已写入 %s(只规划,画布未改)\n", outPath)
				if out.Verdict == "pass" && out.ApplyRefusal == "" {
					fmt.Fprintf(stdout, "下一步 → 落地:%s\n  不落地就在总结里写明原因\n", zaApplyCommand(autoGroup, zaDecoupleModeOf(decouple, decoupleAll), groupsPath, outPath))
				}
			}
			if !apply {
				if out.Verdict != "pass" {
					return fmt.Errorf("zone-arrange: %s", out.Verdict)
				}
				if out.ApplyRefusal != "" {
					fmt.Fprintf(stdout, "只读规划，不能落地：%s\n", out.ApplyRefusal)
					return nil
				}
				fmt.Fprintln(stdout, "dry-run(默认):未改画布 —— 加 --apply 落地(断言① → 页级 sweep → 落位重连 → 断言② → 自检)")
				return nil
			}
			if previewed != nil {
				// 写入的必须就是预览的那一份:页面版本已由 pins 绑定核过,这里再逐字节比方案。
				same, cerr := samePlan(out, previewed)
				if cerr != nil {
					return cerr
				}
				if !same {
					return fmt.Errorf("按当前页面重算的方案与 --plan 不一致(同一页面版本却得到不同方案,通常是 CLI 版本或参数不同)—— 未改动画布,请重新规划")
				}
			}
			var progress zoneArrangeProgress
			if progressJSON {
				progress = newZoneArrangeProgress(stderr)
			}
			aerr := runZoneArrangeApply(pinnedCfg, win, docUUID, out, scene, opts, stdout, stderr, progress)
			// 断言③红 = 位姿与电气已落地并保存,只是框与规划不符:分组照样登记。
			if aerr == nil || strings.HasPrefix(aerr.Error(), "断言③红") {
				if rerr := registerZoneArrangeAutoGroups(pinnedCfg, win, docUUID, out, stdout); rerr != nil {
					fmt.Fprintf(stderr, "⚠ 页面已落地并保存,但自动分组没有登记成功(%v)—— 用 `sch group create` 补登\n", rerr)
				}
			}
			return aerr
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "emit the full two-phase plan + validation as JSON")
	c.Flags().StringVar(&pinsPath, "pins", "", "固定区位置文件 {pageSemanticSha256, zones:{区名:{x,y}}}(区框左下角);页面版本不符即拒绝")
	c.Flags().BoolVar(&autoGroup, "auto-group", false, "给还没入区的器件按核心器件自动分组(只读;结果标 origin=auto,不登记)")
	c.Flags().BoolVar(&decouple, "decouple-wires", false, "处理没有标记的直连导线:引脚同在一个区的保留为导线,落位后按新位置重画(画不通的改端口,方案 wireFallbacks 逐条写原因);跨区或连到区外的改网络端口(每只引脚一个同名端口;没有网络名的按所连芯片引脚自动命名,如 U2_5)。带标记的区内实体直连暂不支持重建，见 applyRefusal")
	c.Flags().BoolVar(&decoupleAll, "decouple-all-wires", false, "把全部无标记直连导线都改成网络端口,区内的也不保留(--decouple-wires 在 2026-12-16 之前的行为)")
	c.Flags().StringVar(&groupsPath, "groups", "", "与 --auto-group 同用:人工归属文件 {pageSemanticSha256, groups:{外围位号:核心位号|null}, cores:[位号]};页面版本不符即拒绝")
	c.Flags().StringVar(&planPath, "plan", "", "与 --apply 同用:按先前 --json 输出的方案落地;页面版本或重算方案不一致即拒绝,不改画布")
	c.Flags().StringVar(&outPath, "out", "", "规划时把完整方案 JSON 写到这个文件(覆盖同名文件),终端只打印人读摘要;该文件就是 --apply --plan 的输入。不能与 --apply 同用")
	c.Flags().StringVar(&scenePath, "scene", "", "离线规划:读一份场景文件 "+zoneArrangeSceneFileSchema+"(components 同 schematic.components.list,wires 同 schematic.wire.list),不连 daemon、不读写画布;须同时带 --auto-group,不能 --apply")
	c.Flags().BoolVar(&progressJSON, "progress-json", false, "--apply 时每个阶段/每件落位向 stderr 写一行 JSON 进度事件")
	c.Flags().BoolVar(&apply, "apply", false, "落地执行:断言①(删除集=重建集) → 页级深度清扫 → 逐件落位重连 → 断言②(曾连接 pin 仍连接) → layout-lint+bridge-check → save;任一红逐步回滚")
	def := defaultPartitionOpts()
	c.Flags().Float64Var(&margin, "margin", def.Margin, "page margin inset from the sheet edge")
	c.Flags().Float64Var(&gutter, "gutter", def.Gutter, "gutter between zone frames (and keep-out inflation)")
	c.Flags().Float64Var(&titleBand, "title-band", def.TitleBand, "height of each zone's title band")
	return c
}
