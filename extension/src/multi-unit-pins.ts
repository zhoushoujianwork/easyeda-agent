/**
 * Pin routing for multi-unit symbols (#389).
 *
 * One physical part can be drawn as several units (`STM32F429IGT6.1/.2/.3`).
 * Every unit carries the same designator and the same non-empty `uniqueId`,
 * and each physical pin number belongs to exactly one unit. So a
 * `designator + pin number` reference stays unambiguous even when several
 * units sit on the same page — as long as those two facts are checked.
 *
 * Anything else that shares a designator (two unrelated parts both called U1,
 * units whose uniqueId is empty or differs, a pin number present in two units)
 * is refused: the caller must name the instance by primitiveId.
 */

export interface PinUnit {
	primitiveId: string;
	uniqueId: string;
	subPartName?: string;
	pinNumbers: string[];
}

/** Why a set of same-designator components is not one multi-unit part; '' when it is. */
export function multiUnitRefusal(units: Array<Pick<PinUnit, 'uniqueId'>>): string {
	if (units.length < 2) return '';
	const ids = new Set(units.map(u => u.uniqueId));
	if (ids.has('')) return 'at least one of them has an empty uniqueId';
	if (ids.size > 1) return `they carry ${ids.size} different uniqueIds (unrelated parts sharing a designator)`;
	return '';
}

/**
 * Assign each wanted pin number to the one unit that owns it.
 * Returns primitiveId → pin numbers, in unit order. Throws a plain Error with a
 * caller-facing message when the reference cannot be routed to exactly one unit.
 */
export function routePinsToUnits(designator: string, units: PinUnit[], wantPins: string[]): Map<string, string[]> {
	if (units.length === 0) {
		throw new Error(`Expected one current-page component with designator "${designator}"; found 0.`);
	}
	const refusal = multiUnitRefusal(units);
	if (refusal) {
		throw new Error(
			`Expected one current-page component with designator "${designator}"; found ${units.length}, and ${refusal}. `
			+ 'Name the instance by primitiveId instead.',
		);
	}
	const label = (u: PinUnit) => u.subPartName || u.primitiveId;
	const routed = new Map<string, string[]>();
	const missing: string[] = [];
	for (const pin of wantPins) {
		const owners = units.filter(u => u.pinNumbers.includes(pin));
		if (owners.length === 0) {
			missing.push(pin);
			continue;
		}
		if (owners.length > 1) {
			throw new Error(
				`"${designator}" pin ${pin} exists in ${owners.length} units (${owners.map(label).join(', ')}). `
				+ 'Name the instance by primitiveId instead.',
			);
		}
		const id = owners[0].primitiveId;
		routed.set(id, [...(routed.get(id) ?? []), pin]);
	}
	if (missing.length) {
		const available = units.flatMap(u => u.pinNumbers);
		throw new Error(`"${designator}" has no pin(s): ${missing.join(', ')}. Available: ${available.join(', ')}.`);
	}
	return routed;
}
