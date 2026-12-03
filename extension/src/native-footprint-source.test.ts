import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import JSZip from 'jszip';

import { parseFootprintSourceHoles, readFootprintLibrarySourceArchive, readProjectFootprintSourceArchive } from './native-footprint-source';
import { projectFootprintSourceInventory, readNativeFootprintSource } from './util';

const pageUuid = '1234567890abcdef';
const page = `{"type":"DOCHEAD"}||{"docType":"SCH_PAGE","uuid":"${pageUuid}"}|\n`;
const footprint = readFileSync(join(__dirname, 'testdata/hongen-footprint-source.efoo'), 'utf8');

async function archive(files: Record<string, string>): Promise<Blob> {
	const zip = new JSZip();
	for (const [name, text] of Object.entries(files)) zip.file(name, text);
	return new Blob([await zip.generateAsync({ type: 'arraybuffer', compression: 'DEFLATE' })]);
}

test('project source archive: unique root epru provides bounded identity metadata for the current SCH_PAGE', async () => {
	const file = await archive({ '工程.epru': footprint + page, 'project2.json': '{"title":"工程"}', 'IMAGE/preview.webp': 'ignored' });
	const inventory = await readProjectFootprintSourceArchive(file, pageUuid);
	assert.equal(inventory.length, 1);
	assert.equal(inventory[0].documentSource.split('\n').filter(Boolean).length, 2, 'only DOCHEAD/META leave the archive reader');
	assert.equal(inventory[0].documentSource.includes('"type":"PAD"'), false);
	assert.deepEqual(readNativeFootprintSource(inventory, 'abe23dba1def1246').source, {
		instanceUuid: 'abe23dba1def1246', uuid: '20c29e37a9b84b4197418483096f9c05', libraryUuid: '0819f05c4eef4c71ace90d822a990e87', sourceKind: 'project-epro2',
	});
});

test('project source archive: ignores geometry source-looking strings in a different document', async () => {
	const source = footprint + page + '{"type":"ATTR"}||{"source":"bad|library"}|\n';
	const inventory = await readProjectFootprintSourceArchive(await archive({ 'one.epru': source }), pageUuid);
	assert.equal(readNativeFootprintSource(inventory, 'abe23dba1def1246').source?.uuid, '20c29e37a9b84b4197418483096f9c05');
});

test('project source archive: accepts the official EOF BLOB without a trailing separator', async () => {
	const source = footprint + page + '{"type":"BLOB"}||{"content":"data:image/png;base64,AA=="}';
	const inventory = await readProjectFootprintSourceArchive(await archive({ 'one.epru': source }), pageUuid);
	assert.equal(readNativeFootprintSource(inventory, 'abe23dba1def1246').source?.uuid, '20c29e37a9b84b4197418483096f9c05');
});

for (const [label, files] of [
	['no epru', { 'project2.json': '{}' }],
	['two root epru files', { 'one.epru': footprint + page, 'two.epru': footprint + page }],
	['nested-only epru', { 'nested/one.epru': footprint + page }],
	['missing current SCH_PAGE', { 'one.epru': footprint }],
	['duplicate current SCH_PAGE', { 'one.epru': footprint + page + page }],
	['malformed project source row', { 'one.epru': footprint + page + 'invalid' }],
] as Array<[string, Record<string, string>]>) {
	test(`project source archive: refuses ${label}`, async () => {
		await assert.rejects(readProjectFootprintSourceArchive(await archive(files), pageUuid));
	});
}

test('project source archive: bounds archive size before reading or decompressing', async () => {
	let reads = 0;
	const huge = { size: 64 * 1024 * 1024 + 1, arrayBuffer: async () => { reads++; return new ArrayBuffer(0); } } as Blob;
	await assert.rejects(readProjectFootprintSourceArchive(huge, pageUuid), /exceeds 64 MiB/);
	assert.equal(reads, 0);
});

test('project source archive: bounds ZIP entry and native row counts', async () => {
	const files: Record<string, string> = { 'one.epru': footprint + page };
	for (let i = 0; i < 2048; i++) files[`unused-${i}`] = '';
	await assert.rejects(readProjectFootprintSourceArchive(await archive(files), pageUuid), /2048 entries/);
	assert.throws(() => projectFootprintSourceInventory(page + '\n'.repeat(200000), pageUuid), /200000 rows/);
});

test('project source archive: rejects a valid-looking JSON source with a corrupt ZIP CRC', async () => {
	const zip = new JSZip(); zip.file('one.epru', footprint + page);
	const raw = await zip.generateAsync({ type: 'arraybuffer', compression: 'STORE' });
	const bytes = new Uint8Array(raw);
	const sourceUuidOffset = Buffer.from(raw).indexOf('20c29e37a9b84b4197418483096f9c05');
	assert.ok(sourceUuidOffset >= 0);
	bytes[sourceUuidOffset] = '3'.charCodeAt(0);
	await assert.rejects(readProjectFootprintSourceArchive(new Blob([raw]), pageUuid), /CRC32/);
});

// #406: TYPE-C-31-M-12 carries its two Ø0.6 mm NPTH pegs as Multi-layer CIRCLE
// fills, which the component API never returns; the footprint library file
// (getFootprintFileByFootprintUuid → .elibz2) does.
const usbcFootprint = readFileSync(join(__dirname, 'testdata/type-c-31-m-12-footprint-source.elibu'), 'utf8');
const usbcUuid = '1b3aee5902b34f5d';

test('footprint library archive: Multi-layer fills and local pads come from the unique root elibu', async () => {
	// A library pack repeats the DOCHEAD row; each copy names the same footprint.
	const head = usbcFootprint.split('\n')[0];
	const file = await archive({ 'ProLib_pc.elibu': `${head}\n${usbcFootprint}`, 'footprint2.json': '{"devices":{}}' });
	const parsed = parseFootprintSourceHoles(await readFootprintLibrarySourceArchive(file), usbcUuid);
	assert.equal(parsed.pads.length, 16);
	assert.deepEqual(parsed.pads.find(p => p.number === 'A1B12'), { number: 'A1B12', x: -125.98, y: 97.405, layer: 1 });
	assert.deepEqual(parsed.fills, [
		{ id: 'e55', layer: 12, path: [['CIRCLE', -114.17, 47.465, 11.811]] },
		{ id: 'e56', layer: 12, path: [['CIRCLE', 114.17, 47.465, 11.811]] },
	], 'only Multi/Hole-layer fills are drill candidates; the other-layer fill is skipped');
});

test('footprint library archive: other documents and malformed sources are refused', async () => {
	assert.throws(() => parseFootprintSourceHoles(usbcFootprint, 'ffffffffffffffff'), /other than this footprint/);
	assert.throws(() => parseFootprintSourceHoles(usbcFootprint.split('\n').slice(1).join('\n'), usbcUuid), /no FOOTPRINT DOCHEAD/);
	assert.throws(() => parseFootprintSourceHoles(usbcFootprint.replace('"num":"A1B12"', '"num":7'), usbcUuid), /lacks number/);
	await assert.rejects(readFootprintLibrarySourceArchive(await archive({ 'a.elibu': usbcFootprint, 'b.elibu': usbcFootprint })), /2 root \.elibu files/);
	await assert.rejects(readFootprintLibrarySourceArchive(await archive({ 'dir/a.elibu': usbcFootprint })), /0 root \.elibu files/);
});
