/// <reference types="@jlceda/pro-api-types" />
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { pcbStackupSet } from './actions';

const layers = (type15 = 'SIGNAL') => [
	{ id: 1, name: 'Top Layer', type: 'SIGNAL' },
	{ id: 2, name: 'Bottom Layer', type: 'SIGNAL' },
	{ id: 15, name: 'Inner1', type: type15 },
	{ id: 16, name: 'Inner2', type: 'SIGNAL' },
];

async function withLayerHost(options: { count?: number; modify?: boolean; modifyType?: boolean; modifyName?: boolean; apply?: boolean; applyType?: boolean; applyName?: boolean; initialType?: string; hostVersion?: string; locked?: number[] }, run: (host: any) => Promise<void>) {
	let count = options.count ?? 2;
	let current: Array<Record<string, unknown>> = layers(options.initialType).map(v => ({ ...v, locked: (options.locked ?? []).includes(v.id) }));
	const host = { countWrites: 0, layerWrites: 0 };
	(globalThis as any).eda = {
		sys_Environment: { getEditorCurrentVersion: () => options.hostVersion ?? '4.1.100' },
		pcb_Layer: {
			getAllLayers: async () => structuredClone(current),
			getTheNumberOfCopperLayers: async () => count,
			setTheNumberOfCopperLayers: async (next: number) => { host.countWrites++; count = next; return true; },
			modifyLayer: async (id: number, props: any) => {
				host.layerWrites++;
				if (options.apply !== false) {
					current = current.map(v => {
						if (v.id !== id) return v;
						const next = { ...v };
						if (props.type !== undefined && options.applyType !== false) next.type = props.type;
						if (props.name !== undefined && options.applyName !== false) next.name = props.name;
						return next;
					});
				}
				if (props.type !== undefined && options.modifyType === false) return false;
				if (props.name !== undefined && options.modifyName === false) return false;
				return options.modify !== false;
			},
		},
	};
	try { await run(host); } finally { delete (globalThis as any).eda; }
}

test('stackup confirms count and layer readback, and repeated request is a no-op', async () => withLayerHost({}, async host => {
	const result = (await pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(result.verified, true); assert.equal(result.partial, false); assert.equal(result.changed, true);
	assert.equal(result.modified[0].actual.type, 'PLANE');
	const repeated = (await pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(repeated.verified, true); assert.equal(repeated.changed, false);
	assert.equal(host.countWrites, 1); assert.equal(host.layerWrites, 1);
}));

test('count success plus rejected layer is an explicit partial failure', async () => withLayerHost({ modify: false, apply: false }, async () => {
	const result = (await pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(result.countVerified, true); assert.equal(result.layersVerified, false);
	assert.equal(result.verified, false); assert.equal(result.partial, true);
	assert.equal(result.modified[0].written, false); assert.equal(result.modified[0].actual.type, 'SIGNAL');
	assert.equal(result.modified[0].outcome, 'host-rejected');
	assert.equal(result.modified[0].reason, 'HOST_MODIFY_LAYER_REJECTED');
	assert.equal(result.layerTypeChangeSupport.status, 'unsupported');
	assert.equal(result.layerTypeChangeSupport.upstreamIssue, 'easyeda/easyeda-api-sdk#44');
}));

test('rejected layer-only write is unverified without claiming partial mutation', async () => withLayerHost({ count: 4, modify: false, apply: false }, async () => {
	const result = (await pcbStackupSet({ layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(result.changed, false); assert.equal(result.verified, false); assert.equal(result.partial, false);
	assert.equal(result.modified[0].outcome, 'host-rejected');
}));

test('a false/no-op host result is accepted only when fresh state already matches', async () => withLayerHost({ count: 4, initialType: 'PLANE', modify: false, apply: false }, async host => {
	const result = (await pcbStackupSet({ layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(result.verified, true); assert.equal(result.changed, false); assert.equal(host.layerWrites, 0);
	assert.equal(result.modified[0].outcome, 'already-matches');
}));

test('host true without a state change is classified as a no-op, not success', async () => withLayerHost({ count: 4, modify: true, apply: false }, async () => {
	const result = (await pcbStackupSet({ layers: [{ id: 15, type: 'plane' }] })).result as any;
	assert.equal(result.modified[0].written, true);
	assert.equal(result.modified[0].outcome, 'host-noop');
	assert.equal(result.modified[0].reason, 'HOST_MODIFY_LAYER_TRUE_NOOP');
	assert.equal(result.verified, false);
	assert.equal(result.layerTypeChangeSupport.status, 'unsupported');
}));

test('type and name are separate writes: a rejected type does not hide a successful name change', async () => withLayerHost({ count: 4, modifyType: false, modifyName: true, applyType: false, applyName: true }, async host => {
	const result = (await pcbStackupSet({ layers: [{ id: 15, type: 'plane', name: 'GND_PLANE' }] })).result as any;
	assert.equal(host.layerWrites, 2);
	const layer = result.modified[0] as any;
	assert.equal(layer.actual.type, 'SIGNAL');
	assert.equal(layer.actual.name, 'GND_PLANE');
	assert.equal(layer.written, false);
	assert.equal(layer.changed, true);
	assert.equal(layer.verified, false);
	assert.equal(layer.operations[0].outcome, 'host-rejected');
	assert.equal(layer.operations[1].outcome, 'verified');
	assert.equal(result.partial, true);
}));

test('stackup result carries the host version used to explain a rejected type change', async () => withLayerHost({ count: 4, modify: false, apply: false, hostVersion: '4.1.100' }, async () => {
	const response = await pcbStackupSet({ layers: [{ id: 15, type: 'plane' }] });
	const result = response.result as any;
	assert.equal(result.hostVersion, '4.1.100');
	assert.equal(result.layerTypeChangeSupport.hostVersion, '4.1.100');
	assert.match(response.warnings![0], /4\.1\.100/);
	assert.match(response.warnings![0], /easyeda-api-sdk#44/);
}));

// #151: a handler must not throw once the canvas changed. Every entry problem
// that can be seen from the payload and target count is refused before the
// first write; a layer-table problem after a count change is reported, not thrown.
test('invalid entries are refused before the count write', async () => withLayerHost({}, async host => {
	await assert.rejects(pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }, { id: 17, type: 'plane' }] }), /not an inner layer of a 4-layer stackup/);
	await assert.rejects(pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }, { id: 15, type: 'bogus' }] }), /signal\|plane/);
	await assert.rejects(pcbStackupSet({ count: 4, layers: [{ id: 45, type: 'plane' }] }), /inner layers 15\.\.44/);
	assert.equal(host.countWrites, 0); assert.equal(host.layerWrites, 0);
}));

test('a locked layer without a count change is refused before any layer write', async () => withLayerHost({ count: 4, locked: [16] }, async host => {
	await assert.rejects(pcbStackupSet({ layers: [{ id: 15, type: 'plane' }, { id: 16, name: 'GND' }] }), /layer 16 is locked/);
	assert.equal(host.layerWrites, 0);
}));

test('a layer refused after the count change is reported, not thrown', async () => withLayerHost({ locked: [16] }, async host => {
	const result = (await pcbStackupSet({ count: 4, layers: [{ id: 15, type: 'plane' }, { id: 16, name: 'GND' }] })).result as any;
	assert.equal(host.countWrites, 1); assert.equal(host.layerWrites, 1);
	assert.equal(result.modified[0].outcome, 'verified');
	assert.equal(result.modified[1].outcome, 'refused');
	assert.match(result.modified[1].refused, /layer 16 is locked/);
	assert.equal(result.verified, false); assert.equal(result.partial, true);
}));
