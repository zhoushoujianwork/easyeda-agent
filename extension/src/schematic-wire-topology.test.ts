/// <reference types="@jlceda/pro-api-types" />
import assert from 'node:assert/strict';
import { test, beforeEach } from 'node:test';

beforeEach(t => {
	const globals = globalThis as any, previous = globals.window;
	const document = { uuid: 'page', tabId: 'page@project', profileSetting: { readonlyMode: false } };
	globals.window = { SCH: { docMemoryManager: { getActiveDoc: () => document }, app: { actionRunner: { running: false, currentAction: null } } } };
	(t as import('node:test').TestContext).after(() => { globals.window = previous; });
});
import { collectWireSegments, connectivityWireSegments, planSchDeleteCascadeTrees, runAction, schematicComponentsList, schematicPinDisconnect } from './actions';
import { classifyWireContact, classifyWireSegment, isDegenerateWireSegment, parseObservedWireLine, physicalWireIslands, wireContactAnchor, type WireSegment } from './schematic-wire-topology';

const H: WireSegment = [-20, 0, 20, 0];
const V: WireSegment = [0, -20, 0, 20];
const wire = (id: string, line: unknown, net = 'A') => ({ getState_PrimitiveId: () => id, getState_Line: () => line, getState_Net: () => net });

test('official dev.5 observed raw segment records preserve source without phantom connectors', () => {
	const raw = [400,650,320,650,400,350,400,650,780,350,400,350];
	const got = collectWireSegments([wire('b', raw, 'XB5')]);
	assert.deepEqual(got.map(s => s.seg), [[400,650,320,650],[400,350,400,650],[780,350,400,350]]);
	assert.deepEqual(got.map(s => s.segmentIndex), [0,1,2]);
	assert.ok(got.every(s => s.rawEncoding === 'flat-segments' && s.wirePrimitiveId === 'b'));
	assert.deepEqual(got[0].rawLine, raw);
	assert.deepEqual(parseObservedWireLine([[780,350,400,350],[400,650,320,650]]).segments, [[780,350,400,350],[400,650,320,650]]);
	assert.deepEqual(parseObservedWireLine([[0,0],[10,0],[10,20]]).segments, [[0,0,10,0],[10,0,10,20]]);
});

test('unknown or missing observed encodings fail closed, including legacy ambiguous flat6', () => {
	for (const raw of [undefined, [], [0,0,10,0,10,20], [0,0,Infinity,20], [[0,0], [1,2,3,4]], [0,0,'10',20]]) {
		assert.throws(() => parseObservedWireLine(raw));
	}
	assert.throws(() => collectWireSegments([{ ...wire('bad', H), getState_Line: () => { throw new Error('unavailable'); } }]));
	assert.throws(() => collectWireSegments([wire('', H)]));
});

test('components.list exposes raw provenance and marks malformed/throwing wire reads unavailable', async t => {
	const globals=globalThis as any, previous=globals.eda;
	t.after(()=>{globals.eda=previous;});
	let line:unknown=H;
	globals.eda={sch_PrimitiveComponent:{getAll:async()=>[]},sch_PrimitiveWire:{getAll:async()=>[wire('w',line)]}};
	const good:any=await schematicComponentsList({includeWires:true});
	assert.equal(good.result.wiresAvailable,true);
	assert.deepEqual(good.result.wires[0].rawLine,H);
	assert.equal(good.result.wires[0].segmentIndex,0);
	assert.equal(good.result.wires[0].rawEncoding,'flat-segments');
	line=[0,0,10,0,10,20];
	const bad:any=await schematicComponentsList({includeWires:true});
	assert.equal(bad.result.wiresAvailable,false);
	assert.deepEqual(bad.result.wires,[]);
	assert.match(bad.result.wiresError,/Ambiguous observed flat wire/);
});

test('contact matrix is invariant under reversal, rotation and translation; names and primitive IDs never join X', () => {
	const cases: Array<[WireSegment, WireSegment, string, number]> = [
		[H,V,'proper-cross',2], [H,[0,0,0,20],'endpoint-touch',1],
		[[-20,0,0,0],[0,0,0,20],'endpoint-touch',1],
		[H,[-5,0,30,0],'collinear-overlap',1], [H,[25,0,40,0],'disjoint',2],
	];
	for (const [a,b,relation,count] of cases) for (let turns=0; turns<4; turns++) for (const reverse of [false,true]) {
		const transform = (s: WireSegment): WireSegment => {
			let points = [[s[0],s[1]],[s[2],s[3]]];
			for (let i=0; i<turns; i++) points = points.map(([x,y]) => [-y,x]);
			if (reverse) points.reverse();
			return points.flatMap(([x,y]) => [x+135,y-70]) as WireSegment;
		};
		const pair = [transform(a),transform(b)];
		assert.equal(classifyWireContact(pair[0],pair[1]), relation);
		assert.equal(physicalWireIslands(pair.map(seg => ({seg}))).length, count);
		const anchor = wireContactAnchor(pair[0], pair[1]);
		if (relation === 'endpoint-touch' || relation === 'collinear-overlap') assert.ok(anchor);
		else assert.equal(anchor, null);
	}
	assert.equal(physicalWireIslands([{seg:H},{seg:V}], [{x:0,y:0}]).length,1);
	assert.equal(classifyWireContact([0,0,1,1],H),'unknown');
	assert.throws(() => physicalWireIslands([{seg:[0,0,1,1]}]));
});

// wire-contact 的 at 必须落在真实接触点上，否则报告只能再反查一次坐标。
// 共线重叠取交集中点，不是任一段的端点；端到端相接取共享端点。
test('wire-contact anchor names the actual touch point, not a segment end', () => {
	// T: vertical arm ends on the horizontal body → its x, the horizontal's y.
	assert.deepEqual(wireContactAnchor([-20,0,20,0],[10,-20,10,0]),{x:10,y:0});
	// L: the shared endpoint.
	assert.deepEqual(wireContactAnchor([0,0,20,0],[20,0,20,20]),{x:20,y:0});
	// Collinear partial overlap [4,6] → midpoint 5.
	assert.deepEqual(wireContactAnchor([0,0,10,0],[4,0,6,0]),{x:5,y:0});
	// Collinear containment [2,10] → midpoint 6.
	assert.deepEqual(wireContactAnchor([0,0,10,0],[2,0,30,0]),{x:6,y:0});
	// End-to-end collinear touch is a point, not the start of either span.
	assert.deepEqual(wireContactAnchor([0,0,10,0],[10,0,20,0]),{x:10,y:0});
	// Identical overlap → its midpoint.
	assert.deepEqual(wireContactAnchor([0,0,20,0],[0,0,20,0]),{x:10,y:0});
	// Vertical collinear overlap [4,6] → midpoint 5.
	assert.deepEqual(wireContactAnchor([0,0,0,10],[0,4,0,6]),{x:0,y:5});
	// Reversing either segment must not move the anchor.
	assert.deepEqual(wireContactAnchor([10,0,0,0],[6,0,4,0]),{x:5,y:0});
	// No contact → no anchor: disjoint, zero-length, non-orthogonal.
	assert.equal(wireContactAnchor([0,0,10,0],[20,0,30,0]),null);
	assert.equal(wireContactAnchor([0,0,0,0],[0,0,10,0]),null);
	assert.equal(wireContactAnchor([0,0,1,1],[0,0,10,0]),null);
});

// ─── Zero-length wire regression (live B04_2_1, 2026-09-20) ───────────────
//
// A single zero-length wire primitive anywhere on a page made
// `physicalWireIslands` throw `Unknown wire contact.`, so `schematic.check` AND
// `schematic.bridgeCheck` failed for the WHOLE page — and with them the `check`
// stage of `sch gate`, which in turn skipped `bridge-check` and `drc`. Reproduced
// on 4 pages of one real project (31 / 15 / 4 / 2 zero-length primitives).
//
// These primitives are contact-neutral by geometry, so the fix drops them from
// contact reasoning and lets the pre-existing `zero-length-wire` WARN rule report
// them. The non-orthogonal refusal is deliberately NOT relaxed here.

test('zero-length segments are contact-neutral: classified, never "unknown"', () => {
	const zero: WireSegment = [1105,870,1105,870];
	assert.equal(classifyWireSegment(zero),'degenerate');
	assert.ok(isDegenerateWireSegment(zero));
	assert.equal(classifyWireSegment(H),'horizontal');
	assert.equal(classifyWireSegment(V),'vertical');
	assert.equal(classifyWireSegment([0,0,1,1]),'non-orthogonal');
	// A non-finite coordinate must never masquerade as a harmless degenerate.
	assert.equal(classifyWireSegment([0,0,NaN,0]),'non-orthogonal');

	// Every pairing with a real segment is disjoint — this is what used to return
	// 'unknown' and abort the run.
	for (const other of [H, V, [0,0,1,1] as WireSegment]) {
		assert.equal(classifyWireContact(zero, other),'disjoint');
		assert.equal(classifyWireContact(other, zero),'disjoint');
	}
	assert.equal(classifyWireContact(zero, [1105,870,1105,870]),'disjoint');

	// A page that contains a zero-length wire still partitions instead of throwing.
	assert.equal(physicalWireIslands([{seg:H},{seg:zero}]).length,2);
});

test('real B04_2_1 shape: one zero-length primitive among real stubs no longer aborts the island model', () => {
	// The exact observed encodings that killed the run: three orthogonal segment
	// records plus a single-segment zero-length primitive at its own coordinate.
	// `e1894` @ (1105,870) is the first trigger named by the differential replay of
	// the stored artifacts (scripts/replay-zero-length-wires-diff.ts) — where the
	// PRE-FIX code throws on all three real pages (31/15/2 zero-length primitives)
	// and the fixed code partitions them.
	const raw = [400,650,320,650,400,350,400,650,780,350,400,350];
	const real = collectWireSegments([wire('b', raw, 'XB5')]);
	const zero = collectWireSegments([wire('e1894', [1105,870,1105,870], 'PGND')]);
	assert.equal(zero.length,1);

	// Pre-fix this threw `Unknown wire contact.` and took check + bridge-check down.
	assert.equal(physicalWireIslands([...real, ...zero]).length,2);

	// connectivityWireSegments removes the degenerate primitive. Its array index
	// is no longer the unfiltered index; reporting must read net and id from
	// this filtered element, not from wireSegs[i].
	const kept = connectivityWireSegments([...real, ...zero]);
	assert.deepEqual(kept.map(s => s.seg), real.map(s => s.seg));
	assert.equal(kept.length,3);

	// Sub-pixel drift is what the platform actually emits; it must classify the same
	// way as an exactly-zero record (observed: [329.9999999999999,69.99999999999987]).
	const drift = collectWireSegments([wire(
		'drift',
		[329.9999999999999,69.99999999999987,329.9999999999999,69.99999999999987],
		'A',
	)]);
	assert.ok(isDegenerateWireSegment(drift[0].seg));
	assert.equal(physicalWireIslands([...real, ...drift]).length,2);

	// The conservative half of the rule: a primitive that MIXES a degenerate record
	// with a real one is left completely alone rather than silently shortened.
	const mixed = collectWireSegments([wire('mixed', [...H, ...([0,0,0,0] as number[])], 'A')]);
	assert.equal(mixed.length,2);
	assert.equal(connectivityWireSegments(mixed).length,2);
	assert.deepEqual(connectivityWireSegments([]),[]);
});

test('check and bridge survive a page whose only defect is a zero-length wire, and still report it', async t => {
	// installScene already anchors pins at the four coords below, so the degenerate
	// record at (0,0) is exactly the field shape that aborted the run.
	installScene(t,{});
	const api=(globalThis as any).eda;
	api.sch_PrimitiveWire.getAll=async()=>[wire('h',H),wire('v',V),wire('zero',[0,0,0,0],'A')];

	// bridge-check must not throw; the degenerate primitive is simply not an island.
	const bridge:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(bridge.result.summary.wireTreesTotal,2);

	// check must not throw either, and must surface the degenerate primitive through
	// the rule that already existed for it.
	const check:any=await runAction('schematic.check',{});
	assert.equal(check.result.summary.zeroLengthWires,1);
	const zeroFinding=check.result.findings.find((f:any)=>f.type==='zero-length-wire');
	assert.ok(zeroFinding,'zero-length-wire must be reported instead of aborting the run');
	assert.equal(zeroFinding.level,'warn');
	assert.equal(zeroFinding.wirePrimitiveId,'zero');
});

test('a non-orthogonal segment is still refused, now with the offending segment named', () => {
	assert.throws(() => physicalWireIslands([{seg:[0,0,1,1]}]),/Non-orthogonal wire segment/);
	assert.throws(() => physicalWireIslands([{seg:[0,0,1,1]}]),/0,0,1,1/);
	assert.throws(() => physicalWireIslands([{seg:[0,0,1,1]}]),/index=0/);
});

test('cascade removes only target-exclusive physical island; same primitive crossing a survivor is retained', () => {
	const targets = [{id:'remove',pins:[{x:-20,y:0}]}], survivor = [{x:0,y:-20}];
	const marker = [{id:'a-flag',x:20,y:0},{id:'b-flag',x:0,y:20}];
	assert.deepEqual(planSchDeleteCascadeTrees(targets,[{id:'a',points:H},{id:'b',points:V}],marker,survivor),[
		{wireIds:['a'],flagIds:['a-flag'],ownerIds:['remove']},
	]);
	assert.deepEqual(planSchDeleteCascadeTrees(targets,[{id:'shared',points:[...H,...V]}],marker,survivor),[]);
	assert.deepEqual(planSchDeleteCascadeTrees(targets,[{id:'a',points:H},{id:'b',points:[0,0,0,-20]}],marker,survivor),[]);
	assert.throws(() => planSchDeleteCascadeTrees(targets,[{id:'bad',points:[0,0,10,0,10,20]}],marker,survivor));
});

function installScene(t: { after: (f: () => void) => void }, opts: { sameNet?: boolean; emptyWireNet?: boolean; missingPinNet?: boolean; missingNetlist?: boolean; markerAtCross?: boolean; markerConflict?: boolean; malformed?: boolean; pinReadFails?: boolean; tee?: boolean } = {}) {
	const globals = globalThis as any, previous = globals.eda;
	t.after(() => { globals.eda = previous; });
	const names = ['A','A',opts.sameNet ? 'A' : 'B',opts.sameNet ? 'A' : 'B'];
	const coords = [[-20,0],[20,0],[0,-20],[0,20]];
	const parts = coords.map(([x,y],i) => ({
		getState_PrimitiveId: () => `p${i}`, getState_ComponentType: () => 'part',
		getState_Designator: () => `R${i+1}`, getState_X: () => x, getState_Y: () => y,
	}));
	const markers = [
		...(opts.markerAtCross ? [{getState_PrimitiveId:()=> 'marker',getState_ComponentType:()=> 'netflag',getState_X:()=>0,getState_Y:()=>0,getState_Net:()=> 'A'}] : []),
		...(opts.markerConflict ? [{getState_PrimitiveId:()=> 'conflict',getState_ComponentType:()=> 'netflag',getState_X:()=>-10,getState_Y:()=>0,getState_Net:()=> 'B'}] : []),
	];
	const netlist = { components: Object.fromEntries(coords.map((_,i) => [`p${i}`, {props:{Designator:`R${i+1}`},pinInfoMap:{one:{number:'1',net:opts.missingPinNet && i === 1 ? '' : names[i]}}}])) };
	globals.eda = {
		dmt_SelectControl: { getCurrentDocumentInfo: async () => ({ uuid: 'page', tabId: 'page@project' }) },
		dmt_EditorControl: { activateDocument: async () => true },
		sch_PrimitiveComponent: {
			getAll: async () => [...parts,...markers],
			getAllPinsByPrimitiveId: async (id: string) => {
				if (opts.pinReadFails) throw new Error('pins unavailable');
				const i=parts.findIndex(p=>p.getState_PrimitiveId()===id);
				return i<0 ? [] : [{getState_PinNumber:()=> '1',getState_PinName:()=> '1',getState_NoConnected:()=>false,getState_X:()=>coords[i][0],getState_Y:()=>coords[i][1]}];
			},
		},
		sch_PrimitiveWire: { getAll: async () => [wire('h',opts.malformed ? [0,0,10,0,10,20] : H,opts.emptyWireNet ? '' : 'A'),wire('v',opts.tee ? [0,-20,0,0] : V,opts.emptyWireNet ? '' : names[2])] },
		sch_ManufactureData: {getNetlistFile: async () => opts.missingNetlist ? undefined : {text:async()=>JSON.stringify(netlist)}},
	};
}

test('check: expanded netlist absence is expected for CBB, while real floating ports and ordinary part mismatches remain (#244)',async t=>{
	installScene(t,{});
	const api=(globalThis as any).eda;
	const component=(id:string,type:string,ref:string)=>({getState_PrimitiveId:()=>id,getState_ComponentType:()=>type,getState_Designator:()=>ref});
	const pin=(number:string,x:number,y:number)=>({getState_PinNumber:()=>number,getState_PinName:()=>number,getState_NoConnected:()=>false,getState_X:()=>x,getState_Y:()=>y});
	api.sch_PrimitiveComponent.getAll=async()=>[component('block','block_symbol','CBB1'),component('ordinary','part','R1')];
	api.sch_PrimitiveComponent.getAllPinsByPrimitiveId=async(id:string)=>id==='block'?[pin('1',-20,0),pin('2',-20,40)]:[pin('1',20,0)];
	api.sch_ManufactureData.getNetlistFile=async()=>({text:async()=>JSON.stringify({components:{}})});
	api.sch_PrimitiveWire.getAll=async()=>[wire('wire',H,'VBUS')];
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.summary.geomNetMismatches,1,'ordinary part missing from netlist must still warn');
	assert.deepEqual(out.result.findings.filter((f:any)=>f.type==='geom-net-mismatch').map((f:any)=>f.designator),['R1']);
	assert.equal(out.result.summary.floatingPins,1);
	assert.deepEqual(out.result.findings.find((f:any)=>f.type==='floating-pin'&&f.designator==='CBB1').pins,['2']);
});

test('check: a bare marker on a CBB port is not physical wire connectivity (#244)',async t=>{
	installScene(t,{});
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[
		{getState_PrimitiveId:()=>'block',getState_ComponentType:()=>'block_symbol',getState_Designator:()=>'CBB1'},
		{getState_PrimitiveId:()=>'marker',getState_ComponentType:()=>'netflag',getState_X:()=>0,getState_Y:()=>0,getState_Net:()=>'GND'},
	];
	api.sch_PrimitiveComponent.getAllPinsByPrimitiveId=async(id:string)=>id==='block'?[{getState_PinNumber:()=>'',getState_PinName:()=>'GND',getState_NoConnected:()=>false,getState_X:()=>0,getState_Y:()=>0}]:[];
	api.sch_ManufactureData.getNetlistFile=async()=>({text:async()=>JSON.stringify({components:{}})});
	api.sch_PrimitiveWire.getAll=async()=>[];
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.summary.floatingPins,1);
	assert.equal(out.result.summary.geomNetMismatches,0);
});

test('check gives bare X INFO only with complete pin evidence; ordinary clean X passes', async t => {
	installScene(t);
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.passed,true);
	assert.equal(out.result.findings.length,1);
	assert.equal(out.result.findings[0].type,'wire-crossing');
	assert.equal(out.result.findings[0].level,'info');
	assert.deepEqual(out.result.findings[0].segments.map((s:any)=>s.primitiveId),['h','v']);
});

test('check derives bare-X evidence from official pins when raw wire nets are empty', async t => {
	installScene(t,{emptyWireNet:true});
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.passed,true);
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing')?.level,'info');
});

for (const opts of [{emptyWireNet:true,missingPinNet:true},{emptyWireNet:true,markerConflict:true}]) test(`empty raw wire net still fails closed on incomplete/conflicting island evidence ${JSON.stringify(opts)}`,async t=>{
	installScene(t,opts);
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.passed,false);
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing')?.level,'error');
});

for (const opts of [{missingNetlist:true},{markerAtCross:true}]) test(`check does not waive ambiguous/anchored X ${JSON.stringify(opts)}`,async t=>{
	installScene(t,opts);
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.passed,false);
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing')?.level,'error');
});

test('check preserves foreign T contact error; unreadable anchors fail instead of proving empty',async t=>{
	installScene(t,{tee:true});
	const out:any=await runAction('schematic.check',{});
	const contact=out.result.findings.find((f:any)=>f.type==='wire-contact'&&f.level==='error');
	assert.ok(contact);
	assert.deepEqual(contact.nets,['A','B']);
	assert.deepEqual(contact.segments.map((s:any)=>s.primitiveId),['h','v']);
	assert.deepEqual(contact.at,{x:0,y:0});
	assert.equal(out.result.summary.wireContacts,1);
});

test('a zero-length wire ahead of a real T still names that T, not the shifted pair',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[];
	api.sch_PrimitiveWire.getAll=async()=>[
		wire('zero',[120,300,120,300],''),
		wire('h',[0,0,40,0],'NET_A'),
		wire('v',[0,0,0,40],'NET_B'),
	];
	const out:any=await runAction('schematic.check',{});
	const contacts=out.result.findings.filter((f:any)=>f.type==='wire-contact');
	assert.equal(contacts.length,1);
	assert.deepEqual(contacts[0].nets,['NET_A','NET_B']);
	assert.deepEqual(contacts[0].segments.map((s:any)=>s.primitiveId),['h','v']);
	assert.deepEqual(contacts[0].segments.map((s:any)=>s.segmentIndex),[0,0]);
	assert.deepEqual(contacts[0].at,{x:0,y:0});
	assert.equal(out.result.summary.wireContacts,1);
	assert.equal(out.result.summary.zeroLengthWires,1);
});

test('leading zero-length wires do not manufacture wire-contact or revoke a verified bare X',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	const original=api.sch_PrimitiveWire.getAll;
	api.sch_PrimitiveWire.getAll=async()=>[wire('zero',[120,300,120,300],''),...await original()];
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.summary.zeroLengthWires,1);
	assert.equal(out.result.summary.wireContacts,0);
	assert.equal(out.result.findings.filter((f:any)=>f.type==='wire-contact').length,0);
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing')?.level,'info');
	assert.deepEqual(out.result.findings.find((f:any)=>f.type==='wire-crossing').segments.map((s:any)=>s.primitiveId),['h','v']);
});

test('disjoint named corners stay free of wire-contact for every leading zero-length count',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[];
	const corner=(id:string,net:string,x:number)=>wire(id,[x,400,x+20,400,x+20,400,x+20,420],net);
	for (const k of [0,1,2,3,4,5]) {
		api.sch_PrimitiveWire.getAll=async()=>[
			...Array.from({length:k},(_,i)=>wire(`z${i}`,[120,300,120,300],'')),
			corner('a','NET_A',40),corner('b','NET_B',140),corner('c','NET_C',240),
		];
		const out:any=await runAction('schematic.check',{});
		const contacts=out.result.findings.filter((f:any)=>f.type==='wire-contact');
		assert.deepEqual(contacts.map((f:any)=>f.nets),[],`k=${k} nets ${JSON.stringify(contacts.map((f:any)=>f.nets))}`);
		assert.equal(out.result.summary.wireContacts,0,`k=${k}`);
		assert.equal(out.result.summary.zeroLengthWires,k,`k=${k}`);
	}
});

test('collinear foreign overlap reports one contact at the overlap midpoint; same net does not',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[];
	api.sch_PrimitiveWire.getAll=async()=>[wire('a',[0,0,40,0],'NET_A'),wire('b',[20,0,60,0],'NET_B')];
	const out:any=await runAction('schematic.check',{});
	const contacts=out.result.findings.filter((f:any)=>f.type==='wire-contact');
	assert.equal(contacts.length,1);
	assert.deepEqual(contacts[0].nets,['NET_A','NET_B']);
	assert.deepEqual(contacts[0].at,{x:30,y:0});
	assert.deepEqual(contacts[0].segments.map((s:any)=>s.primitiveId),['a','b']);
	assert.ok(contacts[0].segments.every((s:any)=>s.rawEncoding==='flat-segments'));
	assert.equal(out.result.summary.wireContacts,1);

	// Same net: physically one net, not a short.
	api.sch_PrimitiveWire.getAll=async()=>[wire('a',[0,0,40,0],'NET_A'),wire('b',[20,0,60,0],'NET_A')];
	const same:any=await runAction('schematic.check',{});
	assert.equal(same.result.findings.filter((f:any)=>f.type==='wire-contact').length,0);
	assert.equal(same.result.summary.wireContacts,0);
});

test('every foreign contact pair is one finding and one summary count',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[];
	api.sch_PrimitiveWire.getAll=async()=>[
		wire('a1',[0,0,20,0],'NET_A'),wire('b1',[10,0,10,-20],'NET_B'),
		wire('a2',[0,20,20,20],'NET_A'),wire('b2',[10,20,10,40],'NET_B'),
	];
	const out:any=await runAction('schematic.check',{});
	const contacts=out.result.findings.filter((f:any)=>f.type==='wire-contact');
	assert.equal(contacts.length,2);
	assert.deepEqual(contacts.map((f:any)=>f.at),[{x:10,y:0},{x:10,y:20}]);
	assert.equal(out.result.summary.wireContacts,2);
	assert.equal(out.result.summary.total,out.result.findings.length);
});

test('one primitive carrying two named segments is a bend, not a foreign contact',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	api.sch_PrimitiveComponent.getAll=async()=>[];
	// The host can merge records of one polyline under one primitive id; the
	// primitive-id guard keeps its own bend out of the foreign-contact rule even
	// when the two records carry different net names.
	api.sch_PrimitiveWire.getAll=async()=>[wire('bent',[0,0,20,0],'NET_A'),wire('bent',[20,0,20,20],'NET_B')];
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.findings.filter((f:any)=>f.type==='wire-contact').length,0);
	assert.equal(out.result.summary.wireContacts,0);
});

for (const sameNet of [false,true]) test(`bridge keeps X as two real islands, sameNet=${sameNet}`,async t=>{
	installScene(t,{sameNet});
	const out:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(out.result.summary.wireTreesTotal,2);
	assert.equal(out.result.summary.bridges,0);
});

test('bridge joins at T and catches two names; X marker also prevents noncontact exemption',async t=>{
	installScene(t,{tee:true});
	const out:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(out.result.summary.wireTreesTotal,1);
	assert.equal(out.result.summary.bridges,1);
});

test('bridge explicit marker at X joins both arms and reports the foreign net',async t=>{
	installScene(t,{markerAtCross:true});
	const out:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(out.result.summary.wireTreesTotal,1);
	assert.equal(out.result.summary.bridges,1);
});

test('an unrelated floating-pin WARN remains blocking beside verified X INFO',async t=>{
	installScene(t);
	const api=(globalThis as any).eda;
	const original=api.sch_PrimitiveComponent.getAllPinsByPrimitiveId;
	api.sch_PrimitiveComponent.getAllPinsByPrimitiveId=async(id:string)=>{
		const pins=await original(id);
		if(id==='p0') pins.push({getState_PinNumber:()=> 'unused',getState_PinName:()=> 'unused',getState_NoConnected:()=>false,getState_X:()=>-30,getState_Y:()=>10});
		return pins;
	};
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing').level,'info');
	assert.ok(out.result.findings.some((f:any)=>f.type==='floating-pin'&&f.level==='warn'));
	assert.equal(out.result.passed,false);
});

test('third wire endpoint at X is explicit contact and never receives bare-X INFO',async t=>{
	installScene(t,{sameNet:true});
	const api=(globalThis as any).eda;
	api.sch_PrimitiveWire.getAll=async()=>[wire('h',H),wire('v',V),wire('branch',[0,0,10,0])];
	const out:any=await runAction('schematic.check',{});
	assert.equal(out.result.findings.find((f:any)=>f.type==='wire-crossing').level,'error');
});

test('one primitive containing noncontact arms remains two bridge islands',async t=>{
	installScene(t,{sameNet:true});
	const api=(globalThis as any).eda;
	api.sch_PrimitiveWire.getAll=async()=>[wire('merged-id',[...V,...H])];
	const out:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(out.result.summary.wireTreesTotal,2);
	assert.equal(out.result.passed,true);
});

test('check and bridge fail on unknown raw line and missing pin geometry',async t=>{
	installScene(t,{malformed:true});
	await assert.rejects(runAction('schematic.check',{}),/Ambiguous observed flat wire/);
	await assert.rejects(runAction('schematic.bridgeCheck',{}),/Ambiguous observed flat wire/);
});

test('bridge missing pin geometry cannot suppress an occupied crossing',async t=>{
	installScene(t,{pinReadFails:true});
	await assert.rejects(runAction('schematic.bridgeCheck',{}),/pin geometry unavailable/);
	await assert.rejects(runAction('schematic.check',{}),/pin geometry unavailable/);
});

function installLegacyScene(t: {after:(f:()=>void)=>void}, inputs: Array<{id:string;line:unknown}>) {
	const globals=globalThis as any, previous=globals.eda;
	t.after(()=>{globals.eda=previous;});
	let live=[...inputs], mutations=0;
	const created:number[][]=[];
	const mock=(w:{id:string;line:unknown}):any=>({...wire(w.id,w.line),getState_Color:()=>null,getState_LineWidth:()=>null,getState_LineType:()=>null});
	const part:any={getState_PrimitiveId:()=> 'part',getState_ComponentType:()=> 'part',getState_Designator:()=> 'R1',getState_X:()=>-20,getState_Y:()=>0};
	globals.eda={
		dmt_SelectControl:{getCurrentDocumentInfo:async()=>({uuid:'page',tabId:'page@project'})},
		sch_PrimitiveComponent:{getAll:async()=>[part],getAllPinsByPrimitiveId:async()=>[{getState_PinNumber:()=> '1',getState_X:()=>-20,getState_Y:()=>0}],modify:async()=>{mutations++;throw new Error('component must not move before refusal');},delete:async()=>{mutations++;return true;}},
		sch_PrimitiveWire:{getAll:async()=>live.map(mock),delete:async(ids:string[])=>{mutations++;live=live.filter(w=>!ids.includes(w.id));return true;},create:async(points:number[])=>{mutations++;created.push(points);const w={id:'new',line:points};live.push(w);return mock(w);}},
		sch_PrimitiveAttribute:{getAll:async()=>[]},
	};
	return {mutations:()=>mutations,created};
}

// Live 2026-10-17: moving the crystal tile left its XTAL_P/XTAL_N stubs without
// names — a native net label is the wire's Name attribute, deleted with the old
// wire and not drawn back by wire.create(…, net). group-move must re-place it,
// shifted, on the recreated wire.
test('legacy group-move re-places a net label on the recreated wire', async t => {
	const fx=installLegacyScene(t,[{id:'h',line:H}]);
	const globals=globalThis as any;
	const prevTypes=globals.EDMT_EditorDocumentType;
	globals.EDMT_EditorDocumentType={HOME:-1,BLANK:0,SCHEMATIC_PAGE:1,PCB:3};
	t.after(()=>{globals.EDMT_EditorDocumentType=prevTypes;});
	const api=globals.eda;
	api.dmt_Project={getCurrentProjectInfo:async()=>({uuid:'project'})};
	api.dmt_SelectControl={getCurrentDocumentInfo:async()=>({uuid:'page',tabId:'tab',documentType:1})};
	const attr=(id:string,parent:string,x:number,y:number):any=>new Proxy({},{get:(_t,k)=>String(k).startsWith('getState_')?()=>({PrimitiveId:id,ParentPrimitiveId:parent,Key:'Name',Value:'XTAL_P',X:x,Y:y,ValueVisible:true,KeyVisible:false} as Record<string,unknown>)[String(k).replace('getState_','')]??null:undefined});
	let attrs:any[]=[attr('old-label','h',-20,20)];
	const placed:number[][]=[];
	api.sch_PrimitiveAttribute={
		getAll:async()=>attrs,
		createNetLabel:async(x:number,y:number,net:string)=>{placed.push([x,y]);const a=attr('new-label','new',x,y);attrs=[...attrs.filter(a=>a.getState_ParentPrimitiveId()!=='h'),a];assert.equal(net,'XTAL_P');return a;},
	};
	api.sch_PrimitiveWire.get=async(id:string)=>({getState_PrimitiveId:()=>id,getState_Net:()=> 'XTAL_P'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.deepEqual(fx.created,[[-10,20,30,20]]);
	assert.deepEqual(placed,[[-10,40]],'the label moves by the same (dx,dy) as its wire');
	assert.equal(out.result.movedLabels.length,1);
	assert.equal(out.result.movedLabels[0].wire,'new');
	assert.equal(out.result.partial,undefined);
});

// #514: a power-flag stub's Name is host-managed. After wire.create(…, net) the
// host brings it back or updates it in place, so no NEW attribute appears; the
// finished move must not come back partial. A Name that is really gone must.
function installLabelMove(t: {after:(f:()=>void)=>void}, opts: {visible:boolean; host:'recreate'|'update-in-place'|'lose'|'duplicate'|'two-names'|'modify-fails'; wireNet?:string}) {
	const fx=installLegacyScene(t,[{id:'h',line:H}]);
	const globals=globalThis as any;
	const prevTypes=globals.EDMT_EditorDocumentType;
	globals.EDMT_EditorDocumentType={HOME:-1,BLANK:0,SCHEMATIC_PAGE:1,PCB:3};
	t.after(()=>{globals.EDMT_EditorDocumentType=prevTypes;});
	const api=globals.eda;
	api.dmt_Project={getCurrentProjectInfo:async()=>({uuid:'project'})};
	api.dmt_SelectControl={getCurrentDocumentInfo:async()=>({uuid:'page',tabId:'tab',documentType:1})};
	const attr=(id:string,parent:string,x:number,y:number,visible:boolean):any=>new Proxy({},{get:(_t,k)=>String(k).startsWith('getState_')?()=>({PrimitiveId:id,ParentPrimitiveId:parent,Key:'Name',Value:'USB_5V',X:x,Y:y,ValueVisible:visible,KeyVisible:false} as Record<string,unknown>)[String(k).replace('getState_','')]??null:undefined});
	let attrs:any[]=[attr('old-name','h',-20,20,opts.visible)];
	const originalCreate=api.sch_PrimitiveWire.create;
	api.sch_PrimitiveWire.create=async(points:number[],net?:string)=>{
		const w=await originalCreate(points);
		attrs=attrs.filter(a=>a.getState_ParentPrimitiveId()!=='h');
		if(opts.host!=='lose'&&opts.host!=='duplicate') attrs.push(attr('auto-name','new',-10,40,false));
		if(opts.host==='two-names') attrs.push(attr('auto-name-2','new',0,40,false));
		return {...w,getState_Net:()=>opts.wireNet??net};
	};
	let creates=0;
	const modifies:Array<[string,unknown]>=[];
	api.sch_PrimitiveAttribute={
		getAll:async()=>attrs,
		createNetLabel:async(x:number,y:number)=>{
			creates++;
			if(opts.host==='update-in-place') attrs=attrs.map(a=>a.getState_PrimitiveId()==='auto-name'?attr('auto-name','new',x,y,true):a);
			if(opts.host==='duplicate') attrs.push(attr('mid-name','new',0,20,true),attr('placed-name','new',x,y,true));
			return undefined;
		},
		modify:async(id:string,p:{x:number;y:number;valueVisible:boolean})=>{
			modifies.push([id,p]);
			if(opts.host==='modify-fails') throw new Error('host refused');
			attrs=attrs.map(a=>a.getState_PrimitiveId()===id?attr(id,'new',p.x,p.y,p.valueVisible):a);
			return attrs.find(a=>a.getState_PrimitiveId()===id);
		},
	};
	api.sch_PrimitiveWire.get=async(id:string)=>({getState_PrimitiveId:()=>id,getState_Net:()=> 'USB_5V'});
	return {fx,creates:()=>creates,modifies};
}

test('group-move keeps a hidden flag-stub Name without creating a label (#514)', async t => {
	const m=installLabelMove(t,{visible:false,host:'recreate'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,undefined);
	assert.equal(out.result.movedLabels.length,1);
	assert.equal(out.result.movedLabels[0].hidden,true);
	assert.equal(m.creates(),0,'a hidden carrier is never redrawn as a visible label');
});

// #516: wire.create(…, net) brings its own (hidden, midpoint) Name. Adding a
// second label beside it left two visible Names after save/reload, so the
// host's Name is moved to the target and shown instead of creating another.
test('group-move reuses the host Name of a recreated wire instead of adding a duplicate (#516)', async t => {
	const m=installLabelMove(t,{visible:true,host:'update-in-place'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,undefined);
	assert.equal(out.result.movedLabels[0].reusedHostName,true);
	assert.equal(out.result.movedLabels[0].primitiveId,'auto-name');
	assert.equal(m.creates(),0,'no second Name is created beside the host one');
	assert.deepEqual(m.modifies,[['auto-name',{x:-10,y:40,valueVisible:true}]]);
});

test('group-move reports an unproven host Name move as partial without adding a label (#516)', async t => {
	const m=installLabelMove(t,{visible:true,host:'modify-fails'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,true);
	assert.match(String(out.result.labelFailures[0].error),/host refused/);
	assert.equal(m.creates(),0);
});

test('group-move refuses to add a label when the recreated wire already has several Names (#516)', async t => {
	const m=installLabelMove(t,{visible:true,host:'two-names'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,true);
	assert.match(String(out.result.labelFailures[0].error),/2 Name attributes/);
	assert.equal(m.creates(),0);
	assert.equal(m.modifies.length,0);
});

test('group-move reports a duplicate Name that appears with the new label as partial (#516)', async t => {
	installLabelMove(t,{visible:true,host:'duplicate'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,true);
	assert.match(String(out.result.labelFailures[0].error),/2 Name attributes/);
});

test('group-move still reports a lost Name as partial (#514)', async t => {
	installLabelMove(t,{visible:true,host:'lose'});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,true);
	assert.equal(out.result.labelFailures.length,1);
	assert.match(String(out.result.labelFailures[0].error),/found 0/);
});

test('group-move reports a hidden Name lost with the wire net as partial (#514)', async t => {
	installLabelMove(t,{visible:false,host:'lose',wireNet:''});
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.equal(out.result.partial,true);
	assert.match(String(out.result.labelFailures[0].error),/Hidden Name/);
});

test('legacy group-move preserves simple single-segment translation',async t=>{
	const fx=installLegacyScene(t,[{id:'h',line:H}]);
	const out:any=await runAction('schematic.group.move',{primitiveIds:['h'],dx:10,dy:20});
	assert.deepEqual(fx.created,[[-10,20,30,20]]);
	assert.equal(out.result.movedWires.length,1);
	assert.equal(fx.mutations(),2);
});

for(const [name,line,extra] of [
	['branched',[...H,0,0,0,20],[]],
	['proper-X',H,[{id:'v',line:V}]],
	['ambiguous-flat6',[0,0,10,0,10,20],[]],
] as Array<[string,unknown,Array<{id:string;line:unknown}>]>) {
	test(`legacy group-move refuses ${name} before even moving selected component`,async t=>{
		const fx=installLegacyScene(t,[{id:'h',line},...extra]);
		await assert.rejects(runAction('schematic.group.move',{primitiveIds:['part','h'],dx:10,dy:20}),(e:any)=>e.code==='PRECONDITION_REFUSED');
		assert.equal(fx.mutations(),0);
	});
	test(`legacy disconnect refuses ${name} without deleting another island`,async t=>{
		const fx=installLegacyScene(t,[{id:'h',line},...extra]);
		await assert.rejects(schematicPinDisconnect({wirePrimitiveId:'h'}),(e:any)=>e.code==='PRECONDITION_REFUSED');
		assert.equal(fx.mutations(),0);
	});
}

test('legacy group-move refuses a new crossing at translated destination before writes',async t=>{
	const fx=installLegacyScene(t,[{id:'h',line:[-20,40,20,40]},{id:'v',line:V}]);
	await assert.rejects(runAction('schematic.group.move',{primitiveIds:['part','h'],dx:0,dy:-40}),/fresh raw snapshot.*compose/);
	assert.equal(fx.mutations(),0);
});

test('legacy disconnect still deletes a verified simple straight stub',async t=>{
	const fx=installLegacyScene(t,[{id:'h',line:H}]);
	const out:any=await schematicPinDisconnect({pinX:-20,pinY:0});
	assert.equal(out.result.disconnected,true);
	assert.deepEqual(out.result.deletedWires,['h']);
	assert.equal(fx.mutations(),1);
});

test('bridge-check: a single-pin stub carrying a net label is labelled, an unnamed one is still an orphan', async t => {
	// Live 2026-10-13: `sch connect --kind net_label` stubs (net name lives on the
	// wire Name attribute, no marker primitive) were all reported ORPHAN although
	// the netlist had them on the right nets.
	installScene(t,{});
	const api=(globalThis as any).eda;
	api.sch_PrimitiveWire.getAll=async()=>[wire('labelled',[-20,0,-50,0],'U0TXD')];
	const labelled:any=await runAction('schematic.bridgeCheck',{});
	assert.equal(labelled.result.trees.filter((x:any)=>x.kind==='ORPHAN').length,0);

	api.sch_PrimitiveWire.getAll=async()=>[wire('bare',[-20,0,-50,0],'')];
	const bare:any=await runAction('schematic.bridgeCheck',{});
	const orphans=bare.result.trees.filter((x:any)=>x.kind==='ORPHAN');
	assert.equal(orphans.length,1);
	assert.deepEqual(orphans[0].pins,['R1:1']);
});
