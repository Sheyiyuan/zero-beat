package keymap

// Key is the portable key vocabulary used by configuration validation.
type Key struct {
	Code rune
	Text string
	Mod  KeyMod
}
type KeyMod uint8

const (
	ModCtrl  KeyMod = 1 << 0
	ModAlt   KeyMod = 1 << 1
	ModShift KeyMod = 1 << 2
	ModSuper KeyMod = 1 << 3
)
const (
	KeySpace     rune = -1
	KeyEnter     rune = -2
	KeyTab       rune = -3
	KeyEscape    rune = -4
	KeyBackspace rune = -5
	KeyDelete    rune = -6
	KeyUp        rune = -7
	KeyDown      rune = -8
	KeyLeft      rune = -9
	KeyRight     rune = -10
	KeyPgUp      rune = -11
	KeyPgDown    rune = -12
	KeyHome      rune = -13
	KeyEnd       rune = -14
	KeyF1        rune = -15
	KeyF2        rune = -16
	KeyF3        rune = -17
	KeyF4        rune = -18
	KeyF5        rune = -19
	KeyF6        rune = -20
	KeyF7        rune = -21
	KeyF8        rune = -22
	KeyF9        rune = -23
	KeyF10       rune = -24
	KeyF11       rune = -25
	KeyF12       rune = -26
)
