import fc from "fast-check";
import { describe, expect, it } from "vitest";
import { propParams } from "../helpers/proptest";
import {
  COVER_SHAPE_TARGET,
  SHAPE_FRAMING_ZOOM_MAX,
  SHAPE_FRAMING_ZOOM_MIN,
  centerCropRect,
  clampFraming,
  framingImageBox,
  framingSourceRect,
  panFramingByFraction,
} from "~/utils/imageShaping";
import {
  CHARM_MAX_SUBSTEPS,
  advanceCharmRope,
  charmIdleSwayEnabled,
  charmRopeEnergy,
  charmRopeSettled,
  createCharmRope,
  normalizeCharmRopeConfig,
} from "~/utils/decoCharm";
import {
  CHARM_POINTER_FOLLOW_MAX_LAG_PX,
  CHARM_POINTER_FOLLOW_SNAP_PX,
  followPointerAnchor,
  pointerFollowAlpha,
} from "~/utils/charmPointerFollow";
import {
  SPRING_PRESETS,
  SPRING_TRAIL,
  SPRING_TRAIL_TAIL,
  resolveSpringMotion,
} from "~/utils/motion";
import {
  TRAIL_PEAK_AT,
  resolvePixelTrailOptions,
  trailAlpha,
  trailShape,
} from "~/composables/usePixelTrail";

const EPS = 1e-6;

describe("BUG-149: cover 16:9 imageShaping crop and preview geometry invariants", () => {
  const dimArb = fc.integer({ min: 16, max: 8000 });
  const targetArb = fc.oneof(
    fc.constant(COVER_SHAPE_TARGET),
    fc.record({ width: fc.integer({ min: 16, max: 2400 }), height: fc.integer({ min: 16, max: 2400 }) }),
  );
  const framingArb = fc.record({
    zoom: fc.oneof(fc.double({ min: -5, max: 10 }), fc.constant(Number.NaN), fc.constant(Number.POSITIVE_INFINITY)),
    centerX: fc.oneof(fc.double({ min: -2, max: 3 }), fc.constant(Number.NaN)),
    centerY: fc.oneof(fc.double({ min: -2, max: 3 }), fc.constant(Number.NaN)),
  });

  it("keeps framingSourceRect inside source bounds, exact to target aspect ratio, and consistent with framingImageBox", () => {
    fc.assert(
      fc.property(dimArb, dimArb, targetArb, framingArb, (sw, sh, target, framing) => {
        const source = { width: sw, height: sh };
        const clamped = clampFraming(framing, source, target);
        expect(clamped.zoom).toBeGreaterThanOrEqual(SHAPE_FRAMING_ZOOM_MIN);
        expect(clamped.zoom).toBeLessThanOrEqual(SHAPE_FRAMING_ZOOM_MAX);
        // Clamp is idempotent (within float tolerance).
        const reclamped = clampFraming(clamped, source, target);
        expect(reclamped.zoom).toBeCloseTo(clamped.zoom, 10);
        expect(reclamped.centerX).toBeCloseTo(clamped.centerX, 10);
        expect(reclamped.centerY).toBeCloseTo(clamped.centerY, 10);

        const rect = framingSourceRect(source, target, framing);
        expect(Number.isFinite(rect.sx) && rect.sx >= -EPS).toBe(true);
        expect(Number.isFinite(rect.sy) && rect.sy >= -EPS).toBe(true);
        expect(rect.sw).toBeGreaterThan(0);
        expect(rect.sh).toBeGreaterThan(0);
        expect(rect.sx + rect.sw).toBeLessThanOrEqual(source.width + 1e-4);
        expect(rect.sy + rect.sh).toBeLessThanOrEqual(source.height + 1e-4);

        // Exact aspect ratio match with target (e.g. 16:9).
        const targetRatio = target.width / target.height;
        expect(Math.abs(rect.sw / rect.sh - targetRatio) / targetRatio).toBeLessThan(1e-6);

        // Preview box covers full frame [0, 1] x [0, 1] (no black borders).
        const box = framingImageBox(source, target, framing);
        expect(box.left).toBeLessThanOrEqual(EPS);
        expect(box.top).toBeLessThanOrEqual(EPS);
        expect(box.left + box.width).toBeGreaterThanOrEqual(1 - 1e-4);
        expect(box.top + box.height).toBeGreaterThanOrEqual(1 - 1e-4);
      }),
      propParams(),
    );
  });

  it("matches centerCropRect at default framing and keeps panFramingByFraction in bounds", () => {
    fc.assert(
      fc.property(
        dimArb,
        dimArb,
        fc.double({ min: -5, max: 5, noNaN: true }),
        fc.double({ min: -5, max: 5, noNaN: true }),
        (width, height, dx, dy) => {
          const source = { width, height };
          const base = centerCropRect(source, COVER_SHAPE_TARGET);
          const defRect = framingSourceRect(source, COVER_SHAPE_TARGET);
          expect(defRect.sx).toBeCloseTo(base.sx, 6);
          expect(defRect.sy).toBeCloseTo(base.sy, 6);
          expect(defRect.sw).toBeCloseTo(base.sw, 6);
          expect(defRect.sh).toBeCloseTo(base.sh, 6);

          const panned = panFramingByFraction(
            { zoom: 2, centerX: 0.5, centerY: 0.5 },
            dx,
            dy,
            source,
            COVER_SHAPE_TARGET,
          );
          const pRect = framingSourceRect(source, COVER_SHAPE_TARGET, panned);
          expect(pRect.sx).toBeGreaterThanOrEqual(-EPS);
          expect(pRect.sy).toBeGreaterThanOrEqual(-EPS);
          expect(pRect.sx + pRect.sw).toBeLessThanOrEqual(width + 1e-4);
          expect(pRect.sy + pRect.sh).toBeLessThanOrEqual(height + 1e-4);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-150: cursor charm free-end sway weighting and zero-frequency settling properties", () => {
  it("disables idle sway whenever idleSwayHz === 0 or idleSwayAmp === 0 and stays settled with zero drift", () => {
    fc.assert(
      fc.property(
        fc.double({ min: 0, max: 1.5, noNaN: true }),
        fc.double({ min: 0, max: 40, noNaN: true }),
        (hz, amp) => {
          expect(charmIdleSwayEnabled({ idleSwayHz: hz, idleSwayAmp: amp })).toBe(hz > 0 && amp > 0);
        },
      ),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.integer({ min: 4, max: 20 }),
        fc.double({ min: 1, max: 40, noNaN: true }),
        fc.boolean(),
        (segments, nonZero, zeroHz) => {
          const cfg = normalizeCharmRopeConfig({
            segments,
            idleSwayHz: zeroHz ? 0 : 0.8,
            idleSwayAmp: zeroHz ? nonZero : 0,
            damping: 0.92,
          });
          expect(charmIdleSwayEnabled(cfg)).toBe(false);
          const rope = createCharmRope({ x: 100, y: 100 }, cfg);
          for (let f = 0; f < 180; f += 1) {
            advanceCharmRope(rope, 1 / 60, { x: 100, y: 100 });
          }
          // Strictly vertical: zero lateral sway drift.
          for (const node of rope.nodes) {
            expect(Math.abs(node.x - 100)).toBeLessThan(1e-9);
          }
          expect(charmRopeSettled(rope)).toBe(true);
        },
      ),
      propParams({ numRuns: 40 }),
    );
  });

  it("deflects the free tail strictly further than node 1 under positive sway (free-end weighting)", () => {
    fc.assert(
      fc.property(
        fc.integer({ min: 4, max: 18 }),
        fc.double({ min: 0.3, max: 1.5, noNaN: true }),
        fc.double({ min: 5, max: 40, noNaN: true }),
        (segments, hz, amp) => {
          const cfg = normalizeCharmRopeConfig({
            segments,
            idleSwayHz: hz,
            idleSwayAmp: amp,
            stiffness: 0.5,
          });
          const rope = createCharmRope({ x: 200, y: 50 }, cfg);
          // Advance ~4 substeps so sin(2*pi*hz*t) > 0 and sway pushes right monotonically.
          advanceCharmRope(rope, 4 / 120, { x: 200, y: 50 });
          const nearDisp = Math.abs(rope.nodes[1]!.x - 200);
          const tailDisp = Math.abs(rope.nodes[rope.nodes.length - 1]!.x - 200);
          expect(tailDisp).toBeGreaterThan(nearDisp);
          expect(rope.nodes[0]!.x).toBe(200);
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });
});

describe("BUG-151: cursor charm damped pointer follow bounds and substep finiteness properties", () => {
  it("pointerFollowAlpha stays strictly in (0, 1) and increases monotonically with stiffness", () => {
    fc.assert(
      fc.property(
        fc.double({ min: 0.2, max: 1, noNaN: true }),
        fc.double({ min: 0.2, max: 1, noNaN: true }),
        (s1, s2) => {
          const a1 = pointerFollowAlpha(s1);
          const a2 = pointerFollowAlpha(s2);
          expect(a1).toBeGreaterThan(0);
          expect(a1).toBeLessThan(1);
          if (s1 <= s2) {
            expect(a1).toBeLessThanOrEqual(a2 + 1e-12);
          }
        },
      ),
      propParams(),
    );
  });

  it("caps head lag at CHARM_POINTER_FOLLOW_MAX_LAG_PX, snaps within epsilon, and never produces NaN on huge impulses", () => {
    const coordArb = fc.double({ min: -5000, max: 5000, noNaN: true });
    fc.assert(
      fc.property(
        coordArb,
        coordArb,
        coordArb,
        coordArb,
        fc.double({ min: 0.2, max: 1, noNaN: true }),
        (hx, hy, tx, ty, stiffness) => {
          const head = { x: hx, y: hy };
          const prev = { x: hx - 10, y: hy + 10 };
          const initialGap = Math.hypot(tx - hx, ty - hy);

          followPointerAnchor(head, prev, tx, ty, stiffness);
          const nextGap = Math.hypot(tx - head.x, ty - head.y);

          expect(prev).toEqual(head);
          expect(Number.isFinite(head.x) && Number.isFinite(head.y)).toBe(true);
          expect(nextGap).toBeLessThanOrEqual(CHARM_POINTER_FOLLOW_MAX_LAG_PX + 1e-9);
          if (initialGap <= CHARM_POINTER_FOLLOW_SNAP_PX) {
            expect(head.x).toBe(tx);
            expect(head.y).toBe(ty);
          } else {
            // Smooth follow: moves strictly closer without teleporting past target.
            expect(nextGap).toBeLessThan(initialGap);
            expect(nextGap).toBeGreaterThan(0);
          }
        },
      ),
      propParams(),
    );

    // advanceCharmRope caps substeps at CHARM_MAX_SUBSTEPS and keeps all node coords finite.
    fc.assert(
      fc.property(
        fc.double({ min: -1, max: 60 }),
        fc.oneof(coordArb, fc.constant(Number.NaN), fc.constant(Number.POSITIVE_INFINITY)),
        fc.oneof(coordArb, fc.constant(Number.NaN)),
        (dt, tx, ty) => {
          const cfg = normalizeCharmRopeConfig({ segments: 8, idleSwayHz: 0, idleSwayAmp: 0 });
          const rope = createCharmRope({ x: 0, y: 0 }, cfg);
          const steps = advanceCharmRope(rope, dt, { x: tx, y: ty });
          expect(steps).toBeGreaterThanOrEqual(0);
          expect(steps).toBeLessThanOrEqual(CHARM_MAX_SUBSTEPS);
          for (const node of rope.nodes) {
            expect(Number.isFinite(node.x) && Number.isFinite(node.y)).toBe(true);
          }
          expect(Number.isFinite(charmRopeEnergy(rope))).toBe(true);
        },
      ),
      propParams(),
    );
  });
});

describe("BUG-180: pixel trail spring chain presets, option defaults, and shape curve properties", () => {
  it("keeps head spring strictly stiffer than tail spring and converges under semi-implicit Euler integration", () => {
    // All registered presets are positive finite springs.
    for (const preset of Object.values(SPRING_PRESETS)) {
      expect(Number.isFinite(preset.stiffness) && preset.stiffness > 0).toBe(true);
      expect(Number.isFinite(preset.damping) && preset.damping > 0).toBe(true);
      expect(Number.isFinite(preset.mass) && preset.mass > 0).toBe(true);
    }
    expect(SPRING_TRAIL.stiffness).toBeGreaterThan(SPRING_TRAIL_TAIL.stiffness);
    expect(resolveSpringMotion(SPRING_TRAIL, true)).toMatchObject({ duration: 0 });
    expect(resolveSpringMotion(SPRING_TRAIL, false)).toMatchObject({ type: "spring" });

    // Simulate semi-implicit Euler with interpolated trail spring preset from arbitrary start/target.
    fc.assert(
      fc.property(
        fc.double({ min: -1000, max: 1000, noNaN: true }),
        fc.double({ min: -1000, max: 1000, noNaN: true }),
        fc.double({ min: 0, max: 1, noNaN: true }),
        (start, target, ratio) => {
          const k = SPRING_TRAIL.stiffness + (SPRING_TRAIL_TAIL.stiffness - SPRING_TRAIL.stiffness) * ratio;
          const c = SPRING_TRAIL.damping + (SPRING_TRAIL_TAIL.damping - SPRING_TRAIL.damping) * ratio;
          const m = SPRING_TRAIL.mass + (SPRING_TRAIL_TAIL.mass - SPRING_TRAIL.mass) * ratio;
          const dt = 1 / 60;
          let pos = start;
          let vel = 0;
          for (let step = 0; step < 120; step += 1) {
            const accel = (-k * (pos - target) - c * vel) / m;
            vel += accel * dt;
            pos += vel * dt;
          }
          expect(Number.isFinite(pos) && Number.isFinite(vel)).toBe(true);
          expect(Math.abs(pos - target)).toBeLessThan(Math.max(1, Math.abs(target - start) * 0.01));
        },
      ),
      propParams({ numRuns: 50 }),
    );
  });

  it("trailShape and trailAlpha peak at TRAIL_PEAK_AT, are bounded on all reals, and preserve explicit options over defaults", () => {
    const peakShape = trailShape(TRAIL_PEAK_AT);
    const peakAlpha = trailAlpha(TRAIL_PEAK_AT);

    fc.assert(
      fc.property(fc.double({ min: -2, max: 3, noNaN: true }), (t) => {
        const s = trailShape(t);
        const a = trailAlpha(t);
        expect(s).toBeGreaterThanOrEqual(0.5 - EPS);
        expect(s).toBeLessThanOrEqual(peakShape + EPS);
        expect(a).toBeGreaterThanOrEqual(0);
        expect(a).toBeLessThanOrEqual(peakAlpha + EPS);
      }),
      propParams(),
    );

    fc.assert(
      fc.property(
        fc.option(fc.integer({ min: 4, max: 64 }), { nil: undefined }),
        fc.option(fc.integer({ min: 1, max: 24 }), { nil: undefined }),
        fc.option(fc.integer({ min: 50, max: 2000 }), { nil: undefined }),
        (cellSize, trailLength, lifeMs) => {
          const resolved = resolvePixelTrailOptions({ cellSize, trailLength, lifeMs });
          expect(resolved.cellSize).toBe(cellSize ?? 16);
          expect(resolved.trailLength).toBe(trailLength ?? 9);
          expect(resolved.lifeMs).toBe(lifeMs ?? 180);
          expect(Number.isFinite(resolved.maxCells)).toBe(true);
        },
      ),
      propParams(),
    );
  });
});
