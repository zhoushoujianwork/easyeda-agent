/// <reference types="@jlceda/pro-api-types" />
import { ActionError, type ActionResult, ErrorCodes } from './protocol';
import { describeThrown, requireString } from './util';

type Color = { r: number; g: number; b: number; alpha: number };
type RGBScale = 1 | 255;

function colorChannels(color: Color): number[] {
	return [color.r, color.g, color.b];
}

function readColor(value: unknown): Color {
	const color = value as Color | undefined;
	if (!color || !Number.isFinite(color.alpha) || color.alpha < 0 || color.alpha > 1
		|| !colorChannels(color).every(n => Number.isFinite(n) && n >= 0 && (n <= 1 || Number.isInteger(n) && n <= 255))
		|| (rgbScale(color) === 255 && !colorChannels(color).every(Number.isInteger))) {
		throw new ActionError(ErrorCodes.INVALID_STATE, 'Network color does not use a supported RGBA schema.');
	}
	return { r: color.r, g: color.g, b: color.b, alpha: color.alpha };
}

function rgbScale(color: Color): RGBScale | undefined {
	const rgb = colorChannels(color);
	if (rgb.some(n => n > 1)) return 255;
	if (rgb.some(n => n > 0 && n < 1)) return 1;
	return undefined; // black and integer 0/1 channels alone do not identify the host's units
}

function normalized(color: Color | null, fallback: RGBScale): Color | null {
	if (color === null) return null;
	const scale = rgbScale(color) ?? fallback;
	return { r: color.r / scale, g: color.g / scale, b: color.b / scale, alpha: color.alpha };
}

async function writeScale(before: Color | null): Promise<RGBScale> {
	const known = before && rgbScale(before);
	if (known) return known;
	// An unset net carries no unit information. Infer it from other nets if
	// possible. Fall back to normalized RGB for hosts with no color examples.
	const nets = await eda.pcb_Net.getAllNets();
	const scales = new Set<RGBScale>();
	for (const { color } of nets) {
		if (color === null) continue;
		const scale = rgbScale(readColor(color));
		if (scale) scales.add(scale);
	}
	if (scales.size > 1) {
		throw new ActionError(ErrorCodes.INVALID_STATE, 'Cannot infer RGB units from a board with mixed network color scales.');
	}
	return scales.has(255) ? 255 : 1;
}
const same = (a: Color | null, b: Color | null) => a === null || b === null ? a === b
	: (['r', 'g', 'b', 'alpha'] as const).every(k => Math.abs(a[k] - b[k]) <= 1e-6);

// Null is the editor default. The SDK reserves undefined for an unavailable network.
async function readNetColor(net: string): Promise<Color | null> {
	const raw = await eda.pcb_Net.getNetColor(net);
	if (raw === undefined) {
		throw new ActionError(ErrorCodes.INVALID_STATE, `Network color is unavailable for ${net}.`);
	}
	if (raw !== null) return readColor(raw);
	const names = await eda.pcb_Net.getAllNetsName();
	if (Array.isArray(names) && names.includes(net)) return null;
	throw new ActionError(ErrorCodes.INVALID_STATE, `Network ${net} is not on this board, so its color cannot be read.`);
}

export async function pcbNetColorSet(payload: Record<string, unknown>): Promise<ActionResult> {
	for (const key of Object.keys(payload)) if (!['net', 'color', 'dryRun'].includes(key)) {
		throw new ActionError(ErrorCodes.MISSING_PAYLOAD_FIELD, `Unknown net-color field: ${key}`);
	}
	const net = requireString(payload, 'net'), color = requireString(payload, 'color');
	if (!/^(#[0-9a-f]{6}|default)$/i.test(color) || !net.trim() || (payload.dryRun !== undefined && typeof payload.dryRun !== 'boolean')) {
		throw new ActionError(ErrorCodes.MISSING_PAYLOAD_FIELD, 'net-color requires a non-empty net, #RRGGBB color (or "default" to clear it) and optional boolean dryRun.');
	}
	const current = await readNetColor(net);
	const scale = await writeScale(current);
	const before = normalized(current, scale);
	// "default" clears the network color back to the editor default (null), which also restores an unset network.
	const requested: Color | null = color.toLowerCase() === 'default' ? null
		: { r: parseInt(color.slice(1, 3), 16) / 255, g: parseInt(color.slice(3, 5), 16) / 255, b: parseInt(color.slice(5, 7), 16) / 255, alpha: before?.alpha ?? 1 };
	if (payload.dryRun === true) return { result: { dryRun: true, net, before, requested } };
	if (same(before, requested)) return { result: { net, before, requested, actual: before, changed: false, verified: true, partial: false } };
	let written: boolean | null = null, writeError: string | undefined;
	const native = requested === null || scale === 1 ? requested : {
		r: Math.round(requested.r * scale), g: Math.round(requested.g * scale),
		b: Math.round(requested.b * scale), alpha: requested.alpha,
	};
	try { written = await eda.pcb_Net.setNetColor(net, native); }
	catch (err) { writeError = describeThrown(err); }
	let actual: Color | null = null, readbackError: string | undefined;
	try { actual = normalized(await readNetColor(net), scale); }
	catch (err) { readbackError = describeThrown(err); }
	const verified = written === true && !readbackError && same(actual, requested);
	return { result: { net, before, requested, actual, written, writeError, readbackError, verified, partial: !verified },
		...(!verified ? { warnings: ['Network color was not confirmed; inspect before/actual and do not blindly retry.'] } : {}) };
}
