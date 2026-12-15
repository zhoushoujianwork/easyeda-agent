/// <reference types="@jlceda/pro-api-types" />
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { projectDelete, projectDeletePreview } from './project-delete';

const target = '1234567890abcdef', reference = 'abcdef1234567890';
function fixture(t: import('node:test').TestContext) {
	const old = (globalThis as any).eda;
	const rows = new Map<string, any>([[target, { uuid: target, friendlyName: 'disposable test', teamUuid: 'team', folderUuid: null }],
		[reference, { uuid: reference, friendlyName: 'reference', teamUuid: 'team' }], ['other', { uuid: 'other', friendlyName: 'untouched', teamUuid: 'team' }]]);
	let calls = 0;
	const api = { getCurrentProjectInfo: async () => rows.get(reference), getProjectInfo: async (id: string) => rows.get(id),
		getAllProjectsUuid: async () => [...rows.keys()], deleteProject: (id: string) => { calls++; rows.delete(id); return true; } };
	(globalThis as any).eda = { dmt_Project: api };
	t.after(() => { (globalThis as any).eda = old; });
	return { api, rows, calls: () => calls };
}
const payload = { projectUuid: target, expectedFriendlyName: 'disposable test', expectedTeamUuid: 'team', confirmDelete: true };
test('project deletion preview is read-only and exact deletion retains reference and unrelated projects', async t => {
	const f = fixture(t);
	const preview: any = await projectDeletePreview(payload);
	assert.equal(preview.result.preflightVerified, true); assert.equal(preview.result.supported, true); assert.equal(f.calls(), 0);
	const result: any = await projectDelete(payload);
	assert.equal(result.result.deleted, true); assert.equal(result.result.verified, true); assert.equal(result.result.partial, false);
	assert.deepEqual(result.result.removed, [target]); assert.equal(f.calls(), 1);
	assert.ok(f.rows.has(reference)); assert.ok(f.rows.has('other'));
});
test('identity, active-target, missing-confirmation and unreadable inventory all refuse before mutation', async t => {
	const f = fixture(t);
	for (const patch of [{ expectedFriendlyName: 'wrong' }, { expectedTeamUuid: 'wrong' }, { confirmDelete: false }, { projectUuid: reference }])
		await assert.rejects(projectDelete({ ...payload, ...patch }));
	f.api.getAllProjectsUuid = async () => [];
	await assert.rejects(projectDelete(payload)); assert.equal(f.calls(), 0);
});
test('partial deletion and verification failure never return verified or retry the delete', async t => {
	const f = fixture(t);
	f.api.deleteProject = () => false;
	const result: any = await projectDelete(payload);
	assert.equal(result.result.deleted, null); assert.equal(result.result.verified, false); assert.equal(result.result.partial, true);
	let attempts = 0;
	f.api.deleteProject = () => { attempts++; f.rows.delete(target); f.rows.delete('other'); return true; };
	const collateral: any = await projectDelete(payload);
	assert.equal(collateral.result.verified, false); assert.equal(attempts, 1);
});
test('EasyEDA 4.1.128 deleteProject returning false reports unsupported host status and manual project-list hint (#496)', async t => {
	const f = fixture(t);
	(globalThis as any).eda.sys_Environment = { getEditorCurrentVersion: () => '4.1.128' };
	f.api.deleteProject = () => false;
	const preview: any = await projectDeletePreview(payload);
	const result: any = await projectDelete(payload);
	assert.equal(result.result.verified, false);
	assert.equal(result.result.officialReturn, false);
	assert.equal(result.result.beforeCount, 3);
	assert.equal(result.result.afterCount, 3);
	assert.deepEqual(result.result.removed, []);
	const previewEvidence = JSON.stringify(preview);
	const resultEvidence = JSON.stringify(result);
	assert.equal(preview.result.supported, false);
	assert.equal(preview.result.hostVersion, '4.1.128');
	assert.equal(preview.result.hostStatus, 'unsupported');
	assert.equal(preview.result.reason, 'HOST_DELETE_PROJECT_NOOP');
	assert.match(String(preview.result.nextStep), /project\s*list|工程列表/i);
	assert.equal(result.result.deleted, null);
	assert.equal(result.result.partial, true);
	assert.equal(result.result.hostVersion, '4.1.128');
	assert.equal(result.result.hostStatus, 'unsupported');
	assert.equal(result.result.reason, 'HOST_DELETE_PROJECT_NOOP');
	assert.ok(preview.result.supported === false || /unsupported|4\.1\.128|unverified/i.test(previewEvidence),
		`expected dry-run on 4.1.128 to report unsupported/unverified host status, got: ${previewEvidence}`);
	assert.match(resultEvidence, /manual|手动/i);
	assert.match(resultEvidence, /project\s*list|工程列表/i);
});
test('recorded no-op host 4.1.78 marks preview unsupported while still attempting delete once', async t => {
	const f = fixture(t);
	(globalThis as any).eda.sys_Environment = { getEditorCurrentVersion: () => '4.1.78' };
	let attempts = 0;
	f.api.deleteProject = () => { attempts++; return false; };
	const preview: any = await projectDeletePreview(payload);
	assert.equal(preview.result.supported, false);
	assert.equal(preview.result.hostVersion, '4.1.78');
	assert.equal(preview.result.hostStatus, 'unsupported');
	assert.equal(preview.result.reason, 'HOST_DELETE_PROJECT_NOOP');
	assert.equal(attempts, 0);
	const result: any = await projectDelete(payload);
	assert.equal(attempts, 1);
	assert.equal(result.result.deleted, null);
	assert.equal(result.result.verified, false);
	assert.equal(result.result.partial, true);
	assert.equal(result.result.hostVersion, '4.1.78');
	assert.equal(result.result.hostStatus, 'unsupported');
	assert.equal(result.result.reason, 'HOST_DELETE_PROJECT_NOOP');
});
test('unknown host version keeps callable preview supported with hostStatus unknown and detects no-op on delete', async t => {
	const f = fixture(t);
	(globalThis as any).eda.sys_Environment = { getEditorCurrentVersion: () => '4.2.0' };
	const preview: any = await projectDeletePreview(payload);
	assert.equal(preview.result.supported, true);
	assert.equal(preview.result.hostVersion, '4.2.0');
	assert.equal(preview.result.hostStatus, 'unknown');
	assert.equal(preview.result.reason, undefined);
	f.api.deleteProject = () => true;
	const result: any = await projectDelete(payload);
	assert.equal(result.result.deleted, null);
	assert.equal(result.result.verified, false);
	assert.equal(result.result.partial, true);
	assert.equal(result.result.hostVersion, '4.2.0');
	assert.equal(result.result.hostStatus, 'unsupported');
	assert.equal(result.result.reason, 'HOST_DELETE_PROJECT_NOOP');
	assert.match(JSON.stringify(result.warnings), /project\s*list|工程列表/i);
});
test('missing or throwing sys_Environment never throws and reports hostVersion null with hostStatus unknown', async t => {
	const f = fixture(t);
	const previewMissing: any = await projectDeletePreview(payload);
	assert.equal(previewMissing.result.supported, true);
	assert.equal(previewMissing.result.hostVersion, null);
	assert.equal(previewMissing.result.hostStatus, 'unknown');
	(globalThis as any).eda.sys_Environment = { getEditorCurrentVersion: () => { throw new Error('env unavailable'); } };
	const previewThrow: any = await projectDeletePreview(payload);
	assert.equal(previewThrow.result.supported, true);
	assert.equal(previewThrow.result.hostVersion, null);
	assert.equal(previewThrow.result.hostStatus, 'unknown');
	assert.equal(f.calls(), 0);
});
