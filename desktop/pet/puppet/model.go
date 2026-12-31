package puppet

import (
	"encoding/json"
	"fmt"
	"os"
)

// Model describes a 2D vector puppet rig (loaded from zero.puppet.json).
type Model struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Version           string     `json:"version"`
	ViewBox           [4]float64 `json:"viewBox"`
	DefaultBackground string     `json:"defaultBackground,omitempty"`
	Expressions       []string   `json:"expressions,omitempty"`
	Defs              *Defs      `json:"defs,omitempty"`
	Bones             []Bone     `json:"bones"`
}

// Defs holds shared vector paint definitions such as linear gradients.
type Defs struct {
	LinearGradients []LinearGradientDef `json:"linearGradients,omitempty"`
}

// LinearGradientDef defines an SVG linearGradient in userSpaceOnUse or objectBoundingBox.
type LinearGradientDef struct {
	ID            string         `json:"id"`
	X1            float64        `json:"x1"`
	Y1            float64        `json:"y1"`
	X2            float64        `json:"x2"`
	Y2            float64        `json:"y2"`
	GradientUnits string         `json:"gradientUnits,omitempty"`
	Stops         []GradientStop `json:"stops"`
}

// GradientStop is a single stop in a LinearGradientDef.
type GradientStop struct {
	Offset  float64  `json:"offset"`
	Color   string   `json:"color"`
	Opacity *float64 `json:"opacity,omitempty"`
}

// Bone is a single node in the hierarchical 2D skeleton.
type Bone struct {
	ID           string     `json:"id"`
	Name         string     `json:"name,omitempty"`
	Parent       *string    `json:"parent"`
	Pivot        [2]float64 `json:"pivot"`
	ZIndex       int        `json:"zIndex"`
	Depth        float64    `json:"depth,omitempty"`
	Rigid        bool       `json:"rigid,omitempty"`
	OpacityParam string     `json:"opacityParam,omitempty"`
	Bindings     []Binding  `json:"bindings,omitempty"`
	Spring       *SpringCfg `json:"spring,omitempty"`
	FloatAnim    *FloatAnim `json:"floatAnim,omitempty"`
	Parts        []Part     `json:"parts"`
}

// Binding maps an animation parameter to a local transform property.
type Binding struct {
	Param      string      `json:"param"`
	Property   string      `json:"property"` // tx, ty, rotation, scaleX, scaleY
	Multiplier float64     `json:"multiplier"`
	Offset     float64     `json:"offset,omitempty"`
	Clamp      *[2]float64 `json:"clamp,omitempty"`
}

// SpringCfg configures 2nd-order secondary spring physics on a bone.
type SpringCfg struct {
	Stiffness     float64  `json:"stiffness"`
	Damping       float64  `json:"damping"`
	Mass          *float64 `json:"mass,omitempty"`
	AngleFactor   *float64 `json:"angleFactor,omitempty"`
	XFactor       *float64 `json:"xFactor,omitempty"`
	YFactor       *float64 `json:"yFactor,omitempty"`
	GravityFactor *float64 `json:"gravityFactor,omitempty"`
	MaxAngle      *float64 `json:"maxAngle,omitempty"`
	MaxOffset     *float64 `json:"maxOffset,omitempty"`
}

// FloatAnim configures procedural riseFade particle motion for music notes or sleep Zs.
type FloatAnim struct {
	Kind        string      `json:"kind"` // "riseFade"
	Channel     string      `json:"channel,omitempty"`
	Expressions []string    `json:"expressions,omitempty"`
	Period      float64     `json:"period,omitempty"`
	Phase       float64     `json:"phase,omitempty"`
	Origin      *[2]float64 `json:"origin,omitempty"`
	DriftX      *float64    `json:"driftX,omitempty"`
	DriftY      *float64    `json:"driftY,omitempty"`
	SwayX       *float64    `json:"swayX,omitempty"`
	ScaleFrom   *float64    `json:"scaleFrom,omitempty"`
	ScaleTo     *float64    `json:"scaleTo,omitempty"`
	RotFrom     *float64    `json:"rotFrom,omitempty"`
	RotTo       *float64    `json:"rotTo,omitempty"`
}

// Part is a single vector primitive attached to a bone.
type Part struct {
	ID             string       `json:"id,omitempty"`
	Kind           string       `json:"kind"` // path, rect, ellipse, circle
	D              string       `json:"d,omitempty"`
	X              float64      `json:"x,omitempty"`
	Y              float64      `json:"y,omitempty"`
	Width          float64      `json:"width,omitempty"`
	Height         float64      `json:"height,omitempty"`
	RX             float64      `json:"rx,omitempty"`
	RY             float64      `json:"ry,omitempty"`
	CX             float64      `json:"cx,omitempty"`
	CY             float64      `json:"cy,omitempty"`
	R              float64      `json:"r,omitempty"`
	Fill           string       `json:"fill,omitempty"`
	Stroke         string       `json:"stroke,omitempty"`
	StrokeWidth    float64      `json:"strokeWidth,omitempty"`
	StrokeLinecap  string       `json:"strokeLinecap,omitempty"`
	StrokeLinejoin string       `json:"strokeLinejoin,omitempty"`
	FillRule       string       `json:"fillRule,omitempty"`
	Opacity        *float64     `json:"opacity,omitempty"`
	VisibleWhen    *VisibleWhen `json:"visibleWhen,omitempty"`
}

// VisibleWhen controls conditional part visibility based on expression or parameters.
type VisibleWhen struct {
	Expressions        []string        `json:"expressions,omitempty"`
	ExcludeExpressions []string        `json:"excludeExpressions,omitempty"`
	MinParam           *ParamThreshold `json:"minParam,omitempty"`
	MaxParam           *ParamThreshold `json:"maxParam,omitempty"`
}

// ParamThreshold compares a named pose parameter against a value.
type ParamThreshold struct {
	Param string  `json:"param"`
	Value float64 `json:"value"`
}

// ParseModel decodes a puppet rig from JSON bytes.
func ParseModel(data []byte) (*Model, error) {
	var m Model
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("puppet: parse rig json: %w", err)
	}
	if len(m.Bones) == 0 {
		return nil, fmt.Errorf("puppet: rig has no bones")
	}
	if m.ViewBox[2] <= 0 || m.ViewBox[3] <= 0 {
		m.ViewBox = [4]float64{0, 0, 1024, 1024}
	}
	return &m, nil
}

// LoadModelFile reads and parses a puppet rig JSON file from disk.
func LoadModelFile(path string) (*Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("puppet: read rig %q: %w", path, err)
	}
	return ParseModel(data)
}
