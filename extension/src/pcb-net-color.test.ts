import assert from 'node:assert/strict';
import { test } from 'node:test';
import { pcbNetColorSet } from './pcb-net-color';

test('color preview is read-only; writes preserve alpha and verify normalized channels', async () => {
	let color = { r: 0, g: 0, b: 0, alpha: 0.5 }, writes = 0;
	(globalThis as any).eda = { pcb_Net: {
		getNetColor: async () => ({ ...color }),
		getAllNets: async () => [{ color }],
		setNetColor: async (_: string, next: typeof color) => { writes++; color = next; return true; },
	} };
	try {
		const payload = { net: '+5V', color: '#FF8000' };
		assert.equal((await pcbNetColorSet({ ...payload, dryRun: true })).result?.dryRun, true);
		assert.equal(writes, 0);
		assert.equal((await pcbNetColorSet(payload)).result?.verified, true);
		assert.deepEqual(color, { r: 1, g: 128 / 255, b: 0, alpha: 0.5 });
		assert.equal((await pcbNetColorSet(payload)).result?.changed, false);
		assert.equal(writes, 1);
	} finally { delete (globalThis as any).eda; }
});

test('invalid input or unavailable network never writes', async () => {
	let writes = 0;
	(globalThis as any).eda = { pcb_Net: { getNetColor: async () => null, getAllNetsName: async () => ['GND'], setNetColor: async () => { writes++; return true; } } };
	try {
		for (const payload of [{ net:'x', color:'#xyz' }, { net:'x', color:'#FF8000' }, { net:'x',color:'#FF8000',typo:true }]) {
			await assert.rejects(pcbNetColorSet(payload));
		}
		assert.equal(writes, 0);
	} finally { delete (globalThis as any).eda; }
});

test('silently dropped write and unavailable final readback are partial failures', async () => {
	for (const drop of [true, false]) {
		let wrote = false;
		(globalThis as any).eda = { pcb_Net: {
			getNetColor: async () => { if (wrote && !drop) throw Error('readback failed'); return {r:0,g:0,b:0,alpha:1}; },
			getAllNets: async () => [],
			setNetColor: async () => { wrote = true; return true; },
		} };
		try {
			const result = (await pcbNetColorSet({ net:'+5V',color:'#FF8000' })).result;
			assert.equal(result?.verified,false); assert.equal(result?.partial,true);
		} finally { delete (globalThis as any).eda; }
	}
});

test('a network that never had a color reads as default, takes a color and can be cleared back', async () => {
	let color: { r: number; g: number; b: number; alpha: number } | null = null;
	let writes = 0;
	(globalThis as any).eda = { pcb_Net: {
		getNetColor: async () => color,
		getAllNets: async () => [{ color }],
		getAllNetsName: async () => ['VBUS', 'GND'],
		setNetColor: async (_: string, next: typeof color) => { writes++; color = next; return true; },
	} };
	try {
		const preview = (await pcbNetColorSet({ net: 'VBUS', color: '#FF8000', dryRun: true })).result;
		assert.equal(preview?.before, null); assert.equal(writes, 0);
		const set = (await pcbNetColorSet({ net: 'VBUS', color: '#FF8000' })).result;
		assert.equal(set?.verified, true); assert.deepEqual(color, { r: 1, g: 128 / 255, b: 0, alpha: 1 });
		const cleared = (await pcbNetColorSet({ net: 'VBUS', color: 'default' })).result;
		assert.equal(cleared?.verified, true); assert.equal(color, null); assert.equal(writes, 2);
		await assert.rejects(pcbNetColorSet({ net: 'NOPE', color: '#FF8000' }));
	} finally { delete (globalThis as any).eda; }
});

test('an unavailable color read cannot verify a reset even if the net still exists', async () => {
	let reads = 0;
	(globalThis as any).eda = { pcb_Net: {
		getNetColor: async () => reads++ === 0 ? { r: 0, g: 0, b: 0, alpha: 1 } : undefined,
		getAllNets: async () => [],
		getAllNetsName: async () => ['VBUS'],
		setNetColor: async () => true,
	} };
	try {
		const result = (await pcbNetColorSet({ net: 'VBUS', color: 'default' })).result;
		assert.equal(result?.verified, false);
		assert.equal(result?.partial, true);
		assert.match(String(result?.readbackError), /unavailable/);
	} finally { delete (globalThis as any).eda; }
});

test('byte RGB hosts use native channel units and preserve alpha on set and readback', async () => {
	let color: { r: number; g: number; b: number; alpha: number } | null = { r: 0, g: 128, b: 255, alpha: 0.5 };
	(globalThis as any).eda = { pcb_Net: {
		getNetColor: async () => color,
		getAllNetsName: async () => ['VBUS'],
		getAllNets: async () => [{ color: { r: 0, g: 128, b: 255, alpha: 1 } }],
		setNetColor: async (_: string, next: typeof color) => { color = next; return true; },
	} };
	try {
		const result = (await pcbNetColorSet({ net: 'VBUS', color: '#FF8000' })).result;
		assert.deepEqual(result?.before, { r: 0, g: 128 / 255, b: 1, alpha: 0.5 });
		assert.equal(result?.verified, true);
		assert.deepEqual(color, { r: 255, g: 128, b: 0, alpha: 0.5 });
		assert.equal((await pcbNetColorSet({ net: 'VBUS', color: 'default' })).result?.verified, true);
		assert.equal(color, null);
		assert.equal((await pcbNetColorSet({ net: 'VBUS', color: '#010001' })).result?.verified, true);
		assert.deepEqual(color, { r: 1, g: 0, b: 1, alpha: 1 });
	} finally { delete (globalThis as any).eda; }
});
