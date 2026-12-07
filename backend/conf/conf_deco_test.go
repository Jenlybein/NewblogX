package conf_test

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"myblogx/conf"
)

func defaultCharm() conf.Charm {
	return conf.Charm{
		Enable: true, LogoSize: conf.CharmLogoSizeDefault, RopeLength: conf.CharmRopeLengthDefault,
		Segments: conf.CharmSegmentsDefault, LineWidth: conf.CharmLineWidthDefault,
		Gravity: conf.CharmGravityDefault, Damping: conf.CharmDampingDefault,
		Stiffness: conf.CharmStiffnessDefault, IdleSwayHz: conf.CharmIdleSwayHzDefault,
		IdleSwayAmp: conf.CharmIdleSwayAmpDefault, FpsCap: conf.CharmFpsCapDefault,
		PointerOffsetX: conf.CharmPointerOffsetXDefault, PointerOffsetY: conf.CharmPointerOffsetYDefault,
	}
}

var charmFields = map[string]func(*conf.Charm) *float64{
	"logo_size":        func(c *conf.Charm) *float64 { return &c.LogoSize },
	"rope_length":      func(c *conf.Charm) *float64 { return &c.RopeLength },
	"segments":         func(c *conf.Charm) *float64 { return &c.Segments },
	"line_width":       func(c *conf.Charm) *float64 { return &c.LineWidth },
	"gravity":          func(c *conf.Charm) *float64 { return &c.Gravity },
	"damping":          func(c *conf.Charm) *float64 { return &c.Damping },
	"stiffness":        func(c *conf.Charm) *float64 { return &c.Stiffness },
	"idle_sway_hz":     func(c *conf.Charm) *float64 { return &c.IdleSwayHz },
	"idle_sway_amp":    func(c *conf.Charm) *float64 { return &c.IdleSwayAmp },
	"fps_cap":          func(c *conf.Charm) *float64 { return &c.FpsCap },
	"pointer_offset_x": func(c *conf.Charm) *float64 { return &c.PointerOffsetX },
	"pointer_offset_y": func(c *conf.Charm) *float64 { return &c.PointerOffsetY },
}

func TestDecoNormalize_参数边界与钳位(t *testing.T) {
	cases := []struct {
		field string
		in    float64
		want  float64
	}{
		// logo_size: 15-70, default 48
		{"logo_size", 4000, conf.CharmLogoSizeMax}, {"logo_size", 70.1, conf.CharmLogoSizeMax},
		{"logo_size", 10, conf.CharmLogoSizeMin}, {"logo_size", 15, 15}, {"logo_size", 70, 70},
		{"logo_size", 60, 60}, {"logo_size", 48, 48}, {"logo_size", 0, conf.CharmLogoSizeDefault},
		{"logo_size", -5, conf.CharmLogoSizeDefault}, {"logo_size", math.NaN(), conf.CharmLogoSizeDefault},
		{"logo_size", math.Inf(1), conf.CharmLogoSizeDefault}, {"logo_size", math.Inf(-1), conf.CharmLogoSizeDefault},
		// fps_cap: 30-160 int, default 60
		{"fps_cap", 1000, conf.CharmFpsCapMax}, {"fps_cap", 160.1, conf.CharmFpsCapMax},
		{"fps_cap", 29.9, conf.CharmFpsCapMin}, {"fps_cap", 30, 30}, {"fps_cap", 160, 160},
		{"fps_cap", 90, 90}, {"fps_cap", 60, 60}, {"fps_cap", 90.4, 90}, {"fps_cap", 90.6, 91},
		{"fps_cap", 0, conf.CharmFpsCapDefault}, {"fps_cap", -30, conf.CharmFpsCapDefault},
		{"fps_cap", math.NaN(), conf.CharmFpsCapDefault}, {"fps_cap", math.Inf(1), conf.CharmFpsCapDefault},
		{"fps_cap", math.Inf(-1), conf.CharmFpsCapDefault},
		// rope_length: 40-240, default 120
		{"rope_length", 4000, conf.CharmRopeLengthMax}, {"rope_length", 241, conf.CharmRopeLengthMax},
		{"rope_length", 10, conf.CharmRopeLengthMin}, {"rope_length", 40, 40}, {"rope_length", 200, 200},
		{"rope_length", 0, conf.CharmRopeLengthDefault}, {"rope_length", -5, conf.CharmRopeLengthDefault},
		{"rope_length", math.NaN(), conf.CharmRopeLengthDefault}, {"rope_length", math.Inf(1), conf.CharmRopeLengthDefault},
		// segments: 4-30 int, default 10
		{"segments", 100, conf.CharmSegmentsMax}, {"segments", 30.6, conf.CharmSegmentsMax},
		{"segments", 30, 30}, {"segments", 1, conf.CharmSegmentsMin}, {"segments", 4, 4},
		{"segments", 16, 16}, {"segments", 0, conf.CharmSegmentsDefault}, {"segments", -3, conf.CharmSegmentsDefault},
		// gravity: 400-4000, default 1600
		{"gravity", 100000, conf.CharmGravityMax}, {"gravity", 100, conf.CharmGravityMin},
		{"gravity", 1600, 1600}, {"gravity", 0, conf.CharmGravityDefault},
		{"gravity", -1, conf.CharmGravityDefault}, {"gravity", math.NaN(), conf.CharmGravityDefault},
		// damping: 0.9-1, default 0.99
		{"damping", 2, conf.CharmDampingMax}, {"damping", 1.001, conf.CharmDampingMax}, {"damping", 1, 1},
		{"damping", 0.5, conf.CharmDampingMin}, {"damping", 0.9, 0.9}, {"damping", 0.99, 0.99},
		{"damping", 0, conf.CharmDampingDefault}, {"damping", -0.2, conf.CharmDampingDefault},
		{"damping", math.NaN(), conf.CharmDampingDefault},
		// line_width: 1-6 (0.1 step), default 2.5
		{"line_width", 4000, conf.CharmLineWidthMax}, {"line_width", 0.2, conf.CharmLineWidthMin},
		{"line_width", 2.54, 2.5}, {"line_width", 2.56, 2.6},
		{"line_width", 0, conf.CharmLineWidthDefault}, {"line_width", -1, conf.CharmLineWidthDefault},
		{"line_width", math.NaN(), conf.CharmLineWidthDefault},
		// idle_sway_hz: 0-1.5 (0 legal), default 0.8
		{"idle_sway_hz", 0, 0}, {"idle_sway_hz", 9, conf.CharmIdleSwayHzMax},
		{"idle_sway_hz", -1, conf.CharmIdleSwayHzDefault}, {"idle_sway_hz", math.NaN(), conf.CharmIdleSwayHzDefault},
		{"idle_sway_hz", 0.8, 0.8},
		// idle_sway_amp: 0-40 (0 legal), default 20
		{"idle_sway_amp", 0, 0}, {"idle_sway_amp", 400, conf.CharmIdleSwayAmpMax},
		{"idle_sway_amp", -5, conf.CharmIdleSwayAmpDefault}, {"idle_sway_amp", math.NaN(), conf.CharmIdleSwayAmpDefault},
		{"idle_sway_amp", 20, 20},
	}
	for _, tc := range cases {
		in := defaultCharm()
		want := defaultCharm()
		*charmFields[tc.field](&in) = tc.in
		*charmFields[tc.field](&want) = tc.want
		if got := (conf.Deco{Charm: in}).Normalize().Charm; got != want {
			t.Fatalf("%s=%v: got %+v, want %+v", tc.field, tc.in, got, want)
		}
	}

	// pointer_offset_x / y: -24..24 int, default 3, 0 & negative legal, two axes independent.
	offsetCases := []struct{ in, want float64 }{
		{100, conf.CharmPointerOffsetXMax}, {24.4, conf.CharmPointerOffsetXMax}, {24, 24},
		{12, 12}, {3, 3}, {0, 0}, {-6, -6}, {-24, -24},
		{-24.4, conf.CharmPointerOffsetXMin}, {-100, conf.CharmPointerOffsetXMin},
		{3.7, 4}, {-3.7, -4}, {-2.5, -3},
		{math.NaN(), conf.CharmPointerOffsetXDefault},
		{math.Inf(1), conf.CharmPointerOffsetXDefault},
		{math.Inf(-1), conf.CharmPointerOffsetXDefault},
	}
	for _, tc := range offsetCases {
		got := (conf.Deco{Charm: conf.Charm{PointerOffsetX: tc.in, PointerOffsetY: tc.in}}).Normalize().Charm
		if got.PointerOffsetX != tc.want || got.PointerOffsetY != tc.want {
			t.Fatalf("pointer_offset=%v: got (%v,%v), want %v", tc.in, got.PointerOffsetX, got.PointerOffsetY, tc.want)
		}
	}
	indep := (conf.Deco{Charm: conf.Charm{PointerOffsetX: -6, PointerOffsetY: 12}}).Normalize().Charm
	if indep.PointerOffsetX != -6 || indep.PointerOffsetY != 12 {
		t.Fatalf("pointer_offset 两轴互相干扰: %+v", indep)
	}
}

func TestDecoNormalize_幂等(t *testing.T) {
	once := conf.Deco{Charm: conf.Charm{LogoSize: 9, RopeLength: 4000, Segments: 100, Gravity: 100000, Damping: 2}}.Normalize()
	if twice := once.Normalize(); once != twice {
		t.Fatalf("Normalize 应幂等: once=%+v twice=%+v", once, twice)
	}
}

func TestCharmUnmarshalJSON_NullZeroAndEnable(t *testing.T) {
	var nullDeco conf.Deco
	if err := json.Unmarshal([]byte(`{"charm":{"idle_sway_hz":null,"idle_sway_amp":null,"pointer_offset_x":null,"pointer_offset_y":null,"fps_cap":null}}`), &nullDeco); err != nil {
		t.Fatalf("解码 null 失败: %v", err)
	}
	c := nullDeco.Charm
	if c.IdleSwayHz != conf.CharmIdleSwayHzDefault || c.IdleSwayAmp != conf.CharmIdleSwayAmpDefault ||
		c.PointerOffsetX != conf.CharmPointerOffsetXDefault || c.PointerOffsetY != conf.CharmPointerOffsetYDefault ||
		c.FpsCap != conf.CharmFpsCapDefault {
		t.Fatalf("null 未回落默认值: %+v", c)
	}

	var zeroDeco conf.Deco
	if err := json.Unmarshal([]byte(`{"charm":{"idle_sway_hz":0,"pointer_offset_x":0}}`), &zeroDeco); err != nil {
		t.Fatalf("解码显式 0 失败: %v", err)
	}
	if zeroDeco.Charm.IdleSwayHz != 0 || zeroDeco.Charm.PointerOffsetX != 0 {
		t.Fatalf("显式 0 未保留: %+v", zeroDeco.Charm)
	}
	if norm := zeroDeco.Normalize().Charm; norm.IdleSwayHz != 0 || norm.PointerOffsetX != 0 {
		t.Fatalf("显式 0 归一化后未保留: %+v", norm)
	}

	var defOn, expOff conf.Deco
	if err := json.Unmarshal([]byte(`{"charm":{"logo_size":60}}`), &defOn); err != nil || !defOn.Charm.Enable {
		t.Fatalf("缺 enable 应默认为 true: err=%v enable=%v", err, defOn.Charm.Enable)
	}
	if err := json.Unmarshal([]byte(`{"charm":{"enable":false}}`), &expOff); err != nil || expOff.Charm.Enable {
		t.Fatalf("显式 enable=false 应保留: err=%v enable=%v", err, expOff.Charm.Enable)
	}
}

func decoCaseInput(t *testing.T, raw json.RawMessage) float64 {
	t.Helper()
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var token string
	if err := json.Unmarshal(raw, &token); err != nil {
		t.Fatalf("无法解析用例 input %s: %v", raw, err)
	}
	switch token {
	case "NaN":
		return math.NaN()
	case "Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	default:
		t.Fatalf("未知字符串输入 %q", token)
		return 0
	}
}

func TestDecoNormalize_共享归一化用例表(t *testing.T) {
	raw, err := os.ReadFile("testdata/deco-charm-normalization.json")
	if err != nil {
		t.Fatalf("读不到共享归一化用例表: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Parameter string          `json:"parameter"`
			Input     json.RawMessage `json:"input"`
			Expected  float64         `json:"expected"`
			Reason    string          `json:"reason"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || len(fixture.Cases) == 0 {
		t.Fatalf("共享归一化用例表无效: err=%v len=%d", err, len(fixture.Cases))
	}
	for _, c := range fixture.Cases {
		t.Run(c.Parameter+"/"+c.Reason, func(t *testing.T) {
			accessor, ok := charmFields[c.Parameter]
			if !ok {
				t.Fatalf("共享用例表出现未知参数 %q", c.Parameter)
			}
			var charm conf.Charm
			*accessor(&charm) = decoCaseInput(t, c.Input)
			got := conf.Deco{Charm: charm}.Normalize().Charm
			if actual := *accessor(&got); actual != c.Expected {
				t.Fatalf("%s(%s) = %v, want %v", c.Parameter, c.Input, actual, c.Expected)
			}
		})
	}
}
