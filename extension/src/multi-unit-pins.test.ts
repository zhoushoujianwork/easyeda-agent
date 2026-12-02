import assert from 'node:assert/strict';
import { test } from 'node:test';

import { multiUnitRefusal, routePinsToUnits } from './multi-unit-pins';

const unit2 = { primitiveId: 'p2', uniqueId: 'gge1', subPartName: 'MCU.2', pinNumbers: ['66', '67'] };
const unit3 = { primitiveId: 'p3', uniqueId: 'gge1', subPartName: 'MCU.3', pinNumbers: ['120', '121'] };

test('a single component takes every pin without a uniqueId check', () => {
	const routed = routePinsToUnits('U1', [{ ...unit2, uniqueId: '' }], ['66', '67']);
	assert.deepEqual([...routed], [['p2', ['66', '67']]]);
});

test('units sharing one non-empty uniqueId are routed pin by pin', () => {
	const routed = routePinsToUnits('U1', [unit2, unit3], ['66', '120', '67']);
	assert.deepEqual([...routed], [['p2', ['66', '67']], ['p3', ['120']]]);
});

test('same designator with an empty or different uniqueId is refused', () => {
	assert.throws(() => routePinsToUnits('U1', [unit2, { ...unit3, uniqueId: '' }], ['66']), /found 2.*empty uniqueId/);
	assert.throws(() => routePinsToUnits('U1', [unit2, { ...unit3, uniqueId: 'gge9' }], ['66']), /found 2.*2 different uniqueIds/);
	assert.match(multiUnitRefusal([unit2, unit3]), /^$/);
});

test('a pin number present in two units is refused', () => {
	assert.throws(() => routePinsToUnits('U1', [unit2, { ...unit3, pinNumbers: ['66'] }], ['66']), /pin 66 exists in 2 units \(MCU\.2, MCU\.3\)/);
});

test('a pin no unit owns is reported with every available pin', () => {
	assert.throws(() => routePinsToUnits('U1', [unit2, unit3], ['66', '9']), /no pin\(s\): 9\. Available: 66, 67, 120, 121/);
});

test('no component at all keeps the found-0 message', () => {
	assert.throws(() => routePinsToUnits('U1', [], ['1']), /found 0/);
});
