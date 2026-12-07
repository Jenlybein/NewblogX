package conf_test

import (
	"encoding/json"
	"math"
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/testkit/proptest"
)

func genWeirdFloat() *rapid.Generator[float64] {
	return rapid.OneOf(
		rapid.Just(math.NaN()),
		rapid.Just(math.Inf(1)),
		rapid.Just(math.Inf(-1)),
		rapid.Just(0.0),
		rapid.Just(-0.0),
		rapid.Float64Range(-1e5, 1e5),
		rapid.Float64Range(-30, 30),
		rapid.Float64Range(0, 2),
	)
}

// TestDecoCharmNullEqualsAbsentAndZeroPreservedProperty verifies BUG-098:
// In Charm.UnmarshalJSON, setting any subset of keys to JSON null produces the
// exact same struct as omitting those keys (falling back to defaults, including
// enable=true), whereas explicit 0 on non-negative/signed fields and explicit
// enable=false are preserved untouched.
func TestDecoCharmNullEqualsAbsentAndZeroPreservedProperty(t *testing.T) {
	numKeys := []string{
		"logo_size", "rope_length", "segments", "line_width",
		"gravity", "damping", "stiffness", "idle_sway_hz",
		"idle_sway_amp", "fps_cap", "pointer_offset_x", "pointer_offset_y",
	}
	proptest.Check(t, func(rt *rapid.T) {
		absentMap := make(map[string]any)
		nullMap := make(map[string]any)

		enableMode := rapid.IntRange(0, 2).Draw(rt, "enableMode") // 0=absent/null, 1=false, 2=true
		switch enableMode {
		case 0:
			nullMap["enable"] = nil
		case 1:
			absentMap["enable"] = false
			nullMap["enable"] = false
		case 2:
			absentMap["enable"] = true
			nullMap["enable"] = true
		}

		explicitVals := make(map[string]float64)
		for _, k := range numKeys {
			mode := rapid.IntRange(0, 2).Draw(rt, "mode_"+k) // 0=absent/null, 1=explicit 0, 2=random finite
			switch mode {
			case 0:
				nullMap[k] = nil
			case 1:
				absentMap[k] = 0.0
				nullMap[k] = 0.0
				explicitVals[k] = 0.0
			case 2:
				v := rapid.Float64Range(-500, 5000).Draw(rt, "val_"+k)
				absentMap[k] = v
				nullMap[k] = v
				explicitVals[k] = v
			}
		}

		rawAbsent, err := json.Marshal(absentMap)
		if err != nil {
			rt.Fatalf("marshal absentMap: %v", err)
		}
		rawNull, err := json.Marshal(nullMap)
		if err != nil {
			rt.Fatalf("marshal nullMap: %v", err)
		}

		var fromAbsent, fromNull conf.Charm
		if err := json.Unmarshal(rawAbsent, &fromAbsent); err != nil {
			rt.Fatalf("unmarshal absent failed: %v", err)
		}
		if err := json.Unmarshal(rawNull, &fromNull); err != nil {
			rt.Fatalf("unmarshal null failed: %v", err)
		}
		if fromAbsent != fromNull {
			rt.Fatalf("JSON null must match absent keys:\nabsent=%+v\n  null=%+v", fromAbsent, fromNull)
		}

		if enableMode == 0 && !fromNull.Enable {
			rt.Fatalf("absent/null enable must default to true")
		}
		if enableMode == 1 && fromNull.Enable {
			rt.Fatalf("explicit enable=false must be preserved")
		}

		// Explicit 0 on zero-capable fields must survive both UnmarshalJSON and Normalize.
		norm := (conf.Deco{Charm: fromNull}).Normalize().Charm
		if v, ok := explicitVals["idle_sway_hz"]; ok && v == 0 && norm.IdleSwayHz != 0 {
			rt.Fatalf("explicit idle_sway_hz=0 lost after Normalize: %v", norm.IdleSwayHz)
		}
		if v, ok := explicitVals["idle_sway_amp"]; ok && v == 0 && norm.IdleSwayAmp != 0 {
			rt.Fatalf("explicit idle_sway_amp=0 lost after Normalize: %v", norm.IdleSwayAmp)
		}
		if v, ok := explicitVals["pointer_offset_x"]; ok && v == 0 && norm.PointerOffsetX != 0 {
			rt.Fatalf("explicit pointer_offset_x=0 lost after Normalize: %v", norm.PointerOffsetX)
		}
		if v, ok := explicitVals["pointer_offset_y"]; ok && v == 0 && norm.PointerOffsetY != 0 {
			rt.Fatalf("explicit pointer_offset_y=0 lost after Normalize: %v", norm.PointerOffsetY)
		}
	})
}

// TestDecoNormalizeBoundsAndIdempotencyProperty verifies BUG-098 clamping across
// finite, extreme, negative, zero, NaN, and ±Inf values, plus idempotency.
func TestDecoNormalizeBoundsAndIdempotencyProperty(t *testing.T) {
	inRange := func(rt *rapid.T, name string, v, lo, hi float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
			rt.Fatalf("%s=%v outside [%v, %v]", name, v, lo, hi)
		}
	}
	proptest.Check(t, func(rt *rapid.T) {
		in := conf.Deco{
			Charm: conf.Charm{
				Enable:         rapid.Bool().Draw(rt, "enable"),
				LogoSize:       genWeirdFloat().Draw(rt, "logo"),
				RopeLength:     genWeirdFloat().Draw(rt, "rope"),
				Segments:       genWeirdFloat().Draw(rt, "seg"),
				LineWidth:      genWeirdFloat().Draw(rt, "lw"),
				Gravity:        genWeirdFloat().Draw(rt, "g"),
				Damping:        genWeirdFloat().Draw(rt, "d"),
				Stiffness:      genWeirdFloat().Draw(rt, "s"),
				IdleSwayHz:     genWeirdFloat().Draw(rt, "hz"),
				IdleSwayAmp:    genWeirdFloat().Draw(rt, "amp"),
				FpsCap:         genWeirdFloat().Draw(rt, "fps"),
				PointerOffsetX: genWeirdFloat().Draw(rt, "ox"),
				PointerOffsetY: genWeirdFloat().Draw(rt, "oy"),
			},
		}

		once := in.Normalize()
		c := once.Charm
		if c.Enable != in.Charm.Enable {
			rt.Fatalf("Normalize altered Enable: want=%v got=%v", in.Charm.Enable, c.Enable)
		}
		inRange(rt, "LogoSize", c.LogoSize, conf.CharmLogoSizeMin, conf.CharmLogoSizeMax)
		inRange(rt, "RopeLength", c.RopeLength, conf.CharmRopeLengthMin, conf.CharmRopeLengthMax)
		inRange(rt, "Segments", c.Segments, conf.CharmSegmentsMin, conf.CharmSegmentsMax)
		inRange(rt, "LineWidth", c.LineWidth, conf.CharmLineWidthMin, conf.CharmLineWidthMax)
		inRange(rt, "Gravity", c.Gravity, conf.CharmGravityMin, conf.CharmGravityMax)
		inRange(rt, "Damping", c.Damping, conf.CharmDampingMin, conf.CharmDampingMax)
		inRange(rt, "Stiffness", c.Stiffness, conf.CharmStiffnessMin, conf.CharmStiffnessMax)
		inRange(rt, "IdleSwayHz", c.IdleSwayHz, conf.CharmIdleSwayHzMin, conf.CharmIdleSwayHzMax)
		inRange(rt, "IdleSwayAmp", c.IdleSwayAmp, conf.CharmIdleSwayAmpMin, conf.CharmIdleSwayAmpMax)
		inRange(rt, "FpsCap", c.FpsCap, conf.CharmFpsCapMin, conf.CharmFpsCapMax)
		inRange(rt, "PointerOffsetX", c.PointerOffsetX, conf.CharmPointerOffsetXMin, conf.CharmPointerOffsetXMax)
		inRange(rt, "PointerOffsetY", c.PointerOffsetY, conf.CharmPointerOffsetYMin, conf.CharmPointerOffsetYMax)

		if c.Segments != math.Trunc(c.Segments) || c.FpsCap != math.Trunc(c.FpsCap) ||
			c.PointerOffsetX != math.Trunc(c.PointerOffsetX) || c.PointerOffsetY != math.Trunc(c.PointerOffsetY) {
			rt.Fatalf("integer fields not integral after Normalize: %+v", c)
		}

		twice := once.Normalize()
		if twice != once {
			rt.Fatalf("Normalize not idempotent:\n once=%+v\ntwice=%+v", once, twice)
		}
	})
}
