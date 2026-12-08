/// <reference types="@jlceda/pro-api-types" />
import { documentTypeLabel } from './eda-context';
import { ActionError, ErrorCodes } from './protocol';
import { captureSchematicReadiness, waitForSchematicReady } from './schematic-readiness';

export class NetlistContextError extends ActionError {
	constructor(message: string) { super(ErrorCodes.INVALID_STATE, message); }
}

/**
 * Export may finish while its annotation updates are still being synchronized.
 * Preserve identity and await the observed transaction; input focus is unrelated.
 * The host starts that RealTimeSync only after the export promise resolves, so
 * require a quiet idle window rather than one idle sample (#256/#257).
 */
export const NETLIST_EXPORT_QUIET_MS = 150;

export async function getSchematicNetlistFile(fileName?: string, type?: ESYS_NetlistType): Promise<File | undefined> {
	let before;
	try { before = await eda.dmt_SelectControl.getCurrentDocumentInfo(); }
	catch (err) { throw new NetlistContextError(`Cannot identify schematic before netlist export: ${String(err)}`); }
	if (!before?.uuid || !before.tabId) throw new NetlistContextError('Netlist export requires an identifiable active schematic tab.');
	// The host exports the netlist of the active schematic only. With a PCB (or any other document) in front, it
	// fails deep inside with "Active schematic document instance is unavailable"; say what to do instead.
	// The host declares the enum as a script-scope global, not a globalThis property: read it bare, like documentTypeLabel.
	const schematicType = typeof EDMT_EditorDocumentType === 'undefined' ? undefined : EDMT_EditorDocumentType.SCHEMATIC_PAGE;
	const activeType = (before as { documentType?: number }).documentType;
	if (schematicType !== undefined && activeType !== undefined && activeType !== schematicType) {
		throw new NetlistContextError(`Netlist export needs an active schematic page, but the active document is ${documentTypeLabel(activeType) ?? `type ${activeType}`} (${before.uuid}). `
			+ 'Switch to a schematic page first: `easyeda doc ls` lists the pages, `easyeda doc switch <page>` activates one.');
	}
	let readiness;
	try { readiness = captureSchematicReadiness({ uuid: before.uuid, tabId: before.tabId }); }
	catch (err) { throw new NetlistContextError(`Cannot verify schematic readiness before netlist export: ${String(err)}`); }
	let file: File | undefined;
	try {
		file = await eda.sch_ManufactureData.getNetlistFile(fileName, type);
	}
	finally {
		try {
			await waitForSchematicReady({ uuid: before.uuid, tabId: before.tabId }, 5000, readiness, NETLIST_EXPORT_QUIET_MS);
		}
		catch (err) {
			if (err instanceof NetlistContextError) throw err;
			throw new NetlistContextError(`Cannot verify schematic readiness after netlist export: ${String(err)}`);
		}
	}
	return file;
}
