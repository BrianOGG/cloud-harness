import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mapObjectContainPoint, normalizeWheelDelta, objectContainContentRect } from '../src/browserInput';

const frame = { imageWidth: 1280, imageHeight: 800, viewportWidth: 1280, viewportHeight: 800 };

test('object-contain coordinate mapping is correct at DPR 1 rendered size', () => {
  // A 900x560 frame box at DPR 1 renders this fixture at 896x560, centered
  // with two CSS px of outer letterbox on each side.
  const rect = { left: 102, top: 50, width: 896, height: 560 };
  const center = mapObjectContainPoint(102 + 448, 50 + 280, rect, frame);
  assert.ok(center);
  assert.equal(center.x, 640);
  assert.equal(center.y, 400);
  assert.equal(mapObjectContainPoint(101, 330, rect, frame), undefined);
  assert.equal(mapObjectContainPoint(999, 330, rect, frame), undefined);
});

test('object-contain coordinate mapping stays in viewport DIP at DPR 2 rendered size', () => {
  // The same visual frame is deliberately not upscaled beyond physical pixels
  // at DPR 2, so the preview draws 640x400 CSS px. Coordinates still map to
  // the 1280x800 viewport DIP space; DPR is never multiplied into them.
  const rect = { left: 230, top: 130, width: 640, height: 400 };
  const center = mapObjectContainPoint(230 + 320, 130 + 200, rect, frame);
  assert.ok(center);
  assert.equal(center.x, 640);
  assert.equal(center.y, 400);
  const quarter = mapObjectContainPoint(230 + 160, 130 + 100, rect, frame);
  assert.ok(quarter);
  assert.equal(quarter.x, 320);
  assert.equal(quarter.y, 200);
});

test('letterbox inside a stretched object-fit img is not a click', () => {
  const element = { left: 0, top: 0, width: 1000, height: 600 };
  const content = objectContainContentRect(element, 1280, 800);
  assert.deepEqual(content, { left: 20, top: 0, width: 960, height: 600 });
  assert.equal(mapObjectContainPoint(10, 300, element, frame), undefined);
  assert.equal(mapObjectContainPoint(990, 300, element, frame), undefined);
  const center = mapObjectContainPoint(500, 300, element, frame);
  assert.ok(center);
  assert.equal(center.x, 640);
  assert.equal(center.y, 400);
});

test('encoded JPEG dimensions are aspect metadata only, never viewport dimensions', () => {
  const scaled = { imageWidth: 640, imageHeight: 400, viewportWidth: 1280, viewportHeight: 800 };
  const rect = { left: 40, top: 20, width: 320, height: 200 };
  const center = mapObjectContainPoint(200, 120, rect, scaled);
  assert.ok(center);
  assert.equal(center.x, 640);
  assert.equal(center.y, 400);
});

test('drag clamping is explicit and does not make ordinary letterbox hits clickable', () => {
  const element = { left: 0, top: 0, width: 1000, height: 600 };
  assert.equal(mapObjectContainPoint(10, 300, element, frame), undefined);
  assert.deepEqual(mapObjectContainPoint(10, 300, element, frame, { clamp: true }), { x: 0, y: 400 });
  assert.deepEqual(mapObjectContainPoint(990, 300, element, frame, { clamp: true }), { x: 1280, y: 400 });
});

test('wheel delta sign and units are preserved after DOM delta-mode normalization', () => {
  assert.deepEqual(normalizeWheelDelta(-12.5, 240, 0, 1280, 800), { x: -12.5, y: 240 });
  assert.deepEqual(normalizeWheelDelta(0, 3, 1, 1280, 800), { x: 0, y: 48 });
  assert.deepEqual(normalizeWheelDelta(0, 0.5, 2, 1280, 800), { x: 0, y: 400 });
});
