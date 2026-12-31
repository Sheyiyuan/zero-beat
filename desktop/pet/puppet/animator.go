package puppet

import (
	"math"
	"math/rand/v2"
)

// Stage represents the 3-stage player/pet activity state machine.
type Stage string

const (
	StagePlaying Stage = "playing"
	StageIdle    Stage = "idle"
	StageSleep   Stage = "sleep"
)

// VibeMode selects how Zero adapts her groove while playing.
type VibeMode string

const (
	VibeAuto VibeMode = "auto"
	VibeSoft VibeMode = "soft"
	VibePop  VibeMode = "pop"
	VibeRock VibeMode = "rock"
)

// FrameState is the complete solved animation output for one frame.
type FrameState struct {
	Stage      Stage
	Expression string
	Pose       Pose
	FX         FrameFX
	SquishSX   float64
	SquishSY   float64
	HopY       float64
	TargetFPS  float32
}

type exprTransition struct {
	phase    string // "idle", "closing", "opening"
	to       string
	t        float64
	closeDur float64
	openDur  float64
}

// Animator drives Zero's full interactive state machine, energy-adaptive groove,
// head-pat jelly squish, poke, drag lean, blink-bridge expressions, and riseFade channels.
type Animator struct {
	stage         Stage
	vibe          VibeMode
	coreOnline    bool
	sleepAfterSec float64

	// External energy signal (from real-time audio monitor or Zero Core tags)
	hasExternalEnergy bool
	externalEnergy    float64

	// Time tracking (seconds)
	clock     float64
	idleSince float64

	// Pointer gaze
	ptrActive bool
	ptrTX     float64
	ptrTY     float64
	ptrCX     float64
	ptrCY     float64

	// Direct gestures
	headPressed  bool
	patting      bool
	patLean      float64
	happyUntil   float64
	annoyedUntil float64
	autoPatUntil float64
	squish       float64
	squishVel    float64
	pokeAt       float64
	pokeDir      float64
	dragging     bool
	dragVx       float64
	landAt       float64

	// Auto-blink
	blinkTimer float64
	blinkEl    float64

	// Critically-damped 2nd-order smoothDamp pose state
	sHeadYaw, vHeadYaw           float64
	sHeadPitch, vHeadPitch       float64
	sHeadRoll, vHeadRoll         float64
	sBodyYaw, vBodyYaw           float64
	sBodyPitch, vBodyPitch       float64
	sBodyRoll, vBodyRoll         float64
	sPupilX, vPupilX             float64
	sPupilY, vPupilY             float64
	sMouthOpen, vMouthOpen       float64
	sBreath, vBreath             float64
	sHairSway, vHairSway         float64
	sHaloSway, vHaloSway         float64
	sBeatAmp, vBeatAmp           float64
	sIdleAmp, vIdleAmp           float64
	sSleepPoseAmp, vSleepPoseAmp float64
	sBreathFreq, vBreathFreq     float64
	sEnergy, vEnergy             float64

	// Continuous phase integrators & dense-drum spring
	breathPhase     float64
	beatPhase       float64
	lastDrumStep    int
	rhythmSquish    float64
	rhythmSquishVel float64
	musicT          float64

	// Blink-bridge expression transitions & continuous fades
	visualExpr   string
	exprTrans    exprTransition
	blushAlpha   float64
	sleepAlpha   float64
	sleepElapsed float64
	musicAlpha   float64
	musicElapsed float64
}

// NewAnimator constructs an Animator with default puppet timing and state.
func NewAnimator(sleepAfterSec float64) *Animator {
	if sleepAfterSec <= 0 {
		sleepAfterSec = 20.0
	}
	return &Animator{
		stage:         StageIdle,
		vibe:          VibeAuto,
		coreOnline:    false,
		sleepAfterSec: sleepAfterSec,
		pokeAt:        -9999,
		pokeDir:       1,
		landAt:        -9999,
		blinkTimer:    2.6,
		blinkEl:       -1,
		sIdleAmp:      1,
		sBreathFreq:   1.45,
		sEnergy:       0.55,
		lastDrumStep:  -1,
		visualExpr:    "default",
		exprTrans:     exprTransition{phase: "idle", to: "default", closeDur: 0.08, openDur: 0.10},
	}
}

// Stage returns the current activity stage.
func (a *Animator) Stage() Stage { return a.stage }

// Vibe returns the current vibe mode.
func (a *Animator) Vibe() VibeMode { return a.vibe }

// SetVibe sets the vibe mode ("auto", "soft", "pop", "rock").
func (a *Animator) SetVibe(v VibeMode) {
	switch v {
	case VibeAuto, VibeSoft, VibePop, VibeRock:
		a.vibe = v
	default:
		a.vibe = VibeAuto
	}
}

// SetSleepAfter sets inactivity seconds before idle transitions to sleep.
func (a *Animator) SetSleepAfter(sec float64) {
	if sec < 3 {
		sec = 3
	}
	a.sleepAfterSec = sec
}

// SyncPlayback updates the animator from Zero Core's online/playing state.
func (a *Animator) SyncPlayback(coreOnline bool, playing bool) {
	prevOnline := a.coreOnline
	a.coreOnline = coreOnline
	if !coreOnline {
		a.stage = StageSleep
		return
	}
	if playing {
		a.stage = StagePlaying
		a.idleSince = a.clock
		return
	}
	// Core is online and paused/idle/stopped.
	if !prevOnline || a.stage == StagePlaying {
		a.stage = StageIdle
		a.idleSince = a.clock
	}
}

// SetExternalEnergy sets the live audio or track-tag energy in [0, 1].
func (a *Animator) SetExternalEnergy(energy float64, valid bool) {
	a.hasExternalEnergy = valid
	if valid {
		a.externalEnergy = Clamp(energy, 0, 1)
	}
}

// TriggerAudioBeat injects a real-time drum onset kick when in auto vibe mode & playing.
func (a *Animator) TriggerAudioBeat(strength float64) {
	if a.stage != StagePlaying || a.vibe != VibeAuto || !a.hasExternalEnergy {
		return
	}
	rockBlend := Smoothstep(0.48, 0.78, a.sEnergy)
	if rockBlend <= 0.08 || a.sBeatAmp <= 0.15 {
		return
	}
	kick := Clamp(strength, 0.2, 1.2) * 3.4 * rockBlend * a.sBeatAmp
	a.rhythmSquishVel += kick
}

// SetPointer updates normalized cursor gaze coordinates in [-1, 1].
func (a *Animator) SetPointer(active bool, tx, ty float64) {
	a.ptrActive = active
	a.ptrTX = Clamp(tx, -1, 1)
	a.ptrTY = Clamp(ty, -1, 1)
}

// WakeToIdle wakes Zero from sleep into awake idle (when core is online, or temporarily when offline).
func (a *Animator) WakeToIdle() {
	a.idleSince = a.clock
	if a.stage == StageSleep && a.coreOnline {
		a.stage = StageIdle
	}
}

// StartHeadPress begins a head-pat press gesture.
func (a *Animator) StartHeadPress() {
	a.WakeToIdle()
	a.headPressed = true
	a.annoyedUntil = 0
	a.squishVel += 3.6
}

// MoveHeadPat updates lateral head-rub lean from pointer delta dx (in DIPs).
func (a *Animator) MoveHeadPat(dx float64) {
	if !a.headPressed {
		return
	}
	a.patting = true
	a.annoyedUntil = 0
	a.patLean = Clamp(a.patLean*0.4+math.Tanh(dx/16.0)*0.6, -1, 1)
}

// EndHeadPress releases the head-pat gesture with a crisp jelly rebound.
func (a *Animator) EndHeadPress() {
	if !a.headPressed {
		return
	}
	a.headPressed = false
	a.patting = false
	a.happyUntil = a.clock + 1.4
	a.squishVel -= 4.8
}

// TriggerAutoPat triggers a short programmatic head-pat bounce (e.g. from menu/test).
func (a *Animator) TriggerAutoPat() {
	a.WakeToIdle()
	a.annoyedUntil = 0
	a.autoPatUntil = a.clock + 0.46
	a.happyUntil = a.clock + 2.0
	a.squishVel += 4.2
}

// TriggerPoke pokes Zero's face/chest, producing a surprised half-lid & damped bounce.
func (a *Animator) TriggerPoke() {
	a.WakeToIdle()
	a.happyUntil = 0
	a.pokeAt = a.clock
	a.pokeDir = -a.pokeDir
	a.annoyedUntil = a.clock + 2.0
}

// SetDragging updates body-drag velocity lean.
func (a *Animator) SetDragging(active bool, vx float64) {
	if a.dragging && !active {
		a.landAt = a.clock
		a.annoyedUntil = a.clock + 0.65
	}
	a.dragging = active
	if active {
		a.dragVx = Clamp(vx, -1, 1)
	}
}

// Step advances the animation state machine by dt seconds and returns the new FrameState.
func (a *Animator) Step(dt float64) FrameState {
	dt = Clamp(dt, 0.001, 0.05)
	a.clock += dt
	now := a.clock

	// Smooth pointer tracking
	targetX, targetY := 0.0, 0.0
	if a.ptrActive {
		targetX, targetY = a.ptrTX, a.ptrTY
	}
	pk := 1.0 - math.Exp(-dt*10.0)
	a.ptrCX += (targetX - a.ptrCX) * pk
	a.ptrCY += (targetY - a.ptrCY) * pk
	a.dragVx *= math.Exp(-dt * 9.0)
	if !a.patting {
		a.patLean *= math.Exp(-dt * 8.0)
	}

	// Auto-transition from awake idle -> sleepy after inactivity window
	interacting := a.headPressed || a.patting || a.dragging || now < a.happyUntil || now < a.annoyedUntil || now < a.autoPatUntil
	if a.stage == StageIdle {
		if interacting {
			a.idleSince = now
		} else if now-a.idleSince >= a.sleepAfterSec {
			a.stage = StageSleep
		}
	}

	// Expression priority: headPressed/pat/happy > drag/poke annoyed > stage
	targetExpr := "default"
	switch {
	case a.headPressed || a.patting || now < a.happyUntil || now < a.autoPatUntil:
		targetExpr = "happy"
	case a.dragging || now < a.annoyedUntil:
		targetExpr = "surprised"
	case a.stage == StageSleep || !a.coreOnline:
		targetExpr = "sleepy"
	default:
		targetExpr = "default"
	}

	// Blink-bridge expression transitions (no jarring 1-frame eye snaps)
	if targetExpr != a.visualExpr {
		if a.exprTrans.phase == "idle" || a.exprTrans.to != targetExpr {
			enteringSleep := targetExpr == "sleepy"
			wakingSleep := a.visualExpr == "sleepy"
			tactilePat := targetExpr == "happy" && (a.headPressed || a.patting)
			closeDur := 0.08
			if enteringSleep {
				closeDur = 0.19
			} else if tactilePat {
				closeDur = 0.055
			}
			openDur := 0.10
			if wakingSleep {
				openDur = 0.15
			} else if enteringSleep {
				openDur = 0.09
			}
			nextT := 0.0
			if a.exprTrans.phase == "closing" {
				nextT = a.exprTrans.t * 0.5
			}
			a.exprTrans = exprTransition{
				phase:    "closing",
				to:       targetExpr,
				t:        nextT,
				closeDur: closeDur,
				openDur:  openDur,
			}
		}
	}
	exprBlink := 0.0
	switch a.exprTrans.phase {
	case "closing":
		a.exprTrans.t += dt / a.exprTrans.closeDur
		exprBlink = Smoothstep(0, 1, a.exprTrans.t)
		if a.exprTrans.t >= 1 {
			a.visualExpr = a.exprTrans.to
			a.exprTrans.phase = "opening"
			a.exprTrans.t = 0
			exprBlink = 1
		}
	case "opening":
		a.exprTrans.t += dt / a.exprTrans.openDur
		exprBlink = 1.0 - Smoothstep(0, 1, a.exprTrans.t)
		if a.exprTrans.t >= 1 {
			a.exprTrans.phase = "idle"
			exprBlink = 0
		}
	}
	expr := a.visualExpr

	// Continuous blush fade & sequential sleep-Z emergence/dissolve
	blushTarget := 0.0
	if targetExpr == "happy" {
		blushTarget = 1.0
	}
	a.blushAlpha += (blushTarget - a.blushAlpha) * (1.0 - math.Exp(-dt*9.5))

	sleepActive := targetExpr == "sleepy" && a.visualExpr == "sleepy"
	if sleepActive {
		if a.sleepAlpha < 0.01 {
			a.sleepElapsed = 0
		}
		a.sleepElapsed += dt
		a.sleepAlpha = math.Min(1.0, a.sleepAlpha+dt/0.38)
	} else {
		if a.sleepAlpha > 0.005 {
			a.sleepElapsed += dt
			a.sleepAlpha = math.Max(0.0, a.sleepAlpha-dt/0.28)
		} else {
			a.sleepAlpha = 0
			a.sleepElapsed = 0
		}
	}

	// Underdamped jelly squash-and-stretch spring for head-pat pressing
	pressingHead := a.headPressed || now < a.autoPatUntil
	squishTarget := 0.0
	if pressingHead {
		squishTarget = 1.0
	}
	subSteps := int(math.Ceil(dt / (1.0 / 120.0)))
	if subSteps < 1 {
		subSteps = 1
	}
	sh := dt / float64(subSteps)
	for i := 0; i < subSteps; i++ {
		acc := 280.0*(squishTarget-a.squish) - 13.5*a.squishVel
		a.squishVel += acc * sh
		a.squish += a.squishVel * sh
	}
	a.squish = Clamp(a.squish, -0.45, 1.35)

	// Auto blink combined with expression-bridge blink
	autoBlink := 0.0
	if expr == "default" && a.exprTrans.phase == "idle" {
		if a.blinkEl >= 0 {
			a.blinkEl += dt
			if a.blinkEl >= 0.21 {
				a.blinkEl = -1
				a.blinkTimer = 2.4 + rand.Float64()*2.8
			} else {
				autoBlink = math.Sin(math.Pi * a.blinkEl / 0.21)
			}
		} else {
			a.blinkTimer -= dt
			if a.blinkTimer <= 0 {
				a.blinkEl = 0
			}
		}
	} else {
		a.blinkEl = -1
	}
	blink := math.Max(autoBlink, exprBlink)

	// Continuous phase integration + 3-tier energy-adaptive groove
	targetEnergy := 0.55
	switch a.vibe {
	case VibeSoft:
		targetEnergy = 0.14
	case VibePop:
		targetEnergy = 0.55
	case VibeRock:
		targetEnergy = 1.0
	case VibeAuto:
		if a.hasExternalEnergy {
			targetEnergy = a.externalEnergy
		} else {
			targetEnergy = 0.55
		}
	}
	a.sEnergy = SmoothDamp(a.sEnergy, targetEnergy, &a.vEnergy, 0.32, dt)
	softBlend := 1.0 - Smoothstep(0.20, 0.45, a.sEnergy)
	rockBlend := Smoothstep(0.48, 0.78, a.sEnergy)

	targetBreathFreq := 1.05
	if a.stage == StagePlaying {
		targetBreathFreq = 1.55 + a.sEnergy*1.1
	} else if a.stage == StageIdle {
		targetBreathFreq = 1.45
	}
	a.sBreathFreq = SmoothDamp(a.sBreathFreq, targetBreathFreq, &a.vBreathFreq, 0.35, dt)
	a.breathPhase += dt * a.sBreathFreq

	// 120 BPM base clock (2.0 beats/sec); slightly brisker in dense rock (132 BPM = 2.2 beats/sec)
	beatRate := 2.0 + rockBlend*0.2
	a.beatPhase += dt * beatRate
	baseBreath := 0.5 - 0.5*math.Cos(a.breathPhase)

	// Per-beat asymmetric Snap & Rebound
	beatFrac := math.Mod(a.beatPhase, 1.0)
	var beatHit float64
	if beatFrac < 0.18 {
		beatHit = Smoothstep(0, 0.18, beatFrac)
	} else {
		beatHit = math.Pow(1.0-(beatFrac-0.18)/0.82, 1.85)
	}

	// Two cleanly coupled musical sway waves:
	// 1) Hair sway at 1.0x full rate (1.0 Hz at 120 BPM): snappy endpoint dwell in pop/rock, dreamy sine in soft ballad
	swayCycle := mod1(a.beatPhase * 0.5)
	var snappyHairSway float64
	if swayCycle < 0.5 {
		snappyHairSway = Smoothstep(0.06, 0.44, swayCycle)*2.0 - 1.0
	} else {
		snappyHairSway = 1.0 - Smoothstep(0.56, 0.94, swayCycle)*2.0
	}
	softHairSway := math.Sin(now * 1.85)
	hairWave := softHairSway*softBlend + snappyHairSway*(1.0-softBlend)

	// 2) Head & Body sway at exact 0.5x half-speed of hair (0.5 Hz at 120 BPM): smooth relaxed cosine across 4 beats in pop/rock, half-rate sine in soft ballad
	headCycle := mod1(a.beatPhase * 0.25)
	relaxedHeadSway := -math.Cos(headCycle * 2.0 * math.Pi)
	softHeadSway := math.Sin(now * 0.925)
	headWave := softHeadSway*softBlend + relaxedHeadSway*(1.0-softBlend)

	// Smoothly blend beat sway, idle daydream sway, and sleepy droop envelopes
	beatTarget := 0.0
	if a.stage == StagePlaying && targetExpr != "sleepy" {
		beatTarget = 1.0
	}
	idleTarget := 0.0
	if a.stage == StageIdle && targetExpr != "sleepy" {
		idleTarget = 1.0
	}
	sleepPoseTarget := 0.0
	if targetExpr == "sleepy" {
		sleepPoseTarget = 1.0
	}
	a.sBeatAmp = SmoothDamp(a.sBeatAmp, beatTarget, &a.vBeatAmp, 0.26, dt)
	a.sIdleAmp = SmoothDamp(a.sIdleAmp, idleTarget, &a.vIdleAmp, 0.28, dt)
	a.sSleepPoseAmp = SmoothDamp(a.sSleepPoseAmp, sleepPoseTarget, &a.vSleepPoseAmp, 0.30, dt)

	// Dense-drum rhythmic Q-bounce spring (full 1.0 press-and-rebound matching head-pat)
	rockPressActive := rockBlend > 0.05 && a.sBeatAmp > 0.1 && beatFrac < 0.30
	rhythmTarget := 0.0
	if rockPressActive {
		rhythmTarget = 1.0 * rockBlend * a.sBeatAmp
	}
	drumStep := int(math.Floor(a.beatPhase))
	if drumStep != a.lastDrumStep {
		a.lastDrumStep = drumStep
		if rockBlend > 0.08 && a.sBeatAmp > 0.15 {
			a.rhythmSquishVel += 4.2 * rockBlend * a.sBeatAmp
		}
	}
	for i := 0; i < subSteps; i++ {
		rAcc := 280.0*(rhythmTarget-a.rhythmSquish) - 11.5*a.rhythmSquishVel
		a.rhythmSquishVel += rAcc * sh
		a.rhythmSquish += a.rhythmSquishVel * sh
	}
	a.rhythmSquish = Clamp(a.rhythmSquish, -0.45, 1.35)

	// Whole-body jelly squash-and-stretch (head-pat + pop micro-bounce + dense-drum rock Q-bounce)
	popBounce := beatHit * 0.22 * (1.0 - softBlend) * (1.0 - rockBlend) * a.sBeatAmp
	totalSquish := Clamp(a.squish+popBounce+a.rhythmSquish, -0.45, 1.40)
	squishSX := 1.0 + totalSquish*0.095
	squishSY := 1.0 - totalSquish*0.125
	hopY := math.Min(0.0, totalSquish*10.0)

	rhythmicBreath := (1.0-softBlend)*(0.18+(0.74+rockBlend*0.22)*beatHit) + softBlend*baseBreath
	breath := (1.0-a.sBeatAmp)*baseBreath + a.sBeatAmp*rhythmicBreath

	gazeScale := 1.0 - 0.80*a.sSleepPoseAmp
	headYaw := a.ptrCX * 0.72 * gazeScale
	headPitch := a.ptrCY * 0.58 * gazeScale
	headRoll := a.ptrCX * 0.22 * gazeScale
	bodyYaw := a.ptrCX * 0.18 * gazeScale
	bodyPitch := a.ptrCY * 0.12 * gazeScale
	bodyRoll := a.ptrCX * 0.12 * gazeScale

	// 1) Playing energy-adaptive groove (head/body at 0.5x rate, hair at 1.0x full rate, halo serenely buoyant)
	swayHeadAmt := 0.13*softBlend + 0.21*(1.0-softBlend)*(1.0-rockBlend) + 0.27*rockBlend
	swayBodyAmt := 0.06*softBlend + 0.10*(1.0-softBlend)*(1.0-rockBlend) + 0.14*rockBlend
	nodHeadAmt := 0.17*(1.0-softBlend) + 0.06*rockBlend
	nodBodyAmt := 0.10*(1.0-softBlend) + 0.05*rockBlend
	headRoll += headWave * swayHeadAmt * a.sBeatAmp
	bodyRoll += headWave * swayBodyAmt * a.sBeatAmp
	headPitch += ((beatHit*nodHeadAmt - 0.04*(1.0-softBlend)) + a.rhythmSquish*0.14) * a.sBeatAmp
	bodyPitch += ((beatHit*nodBodyAmt - 0.025*(1.0-softBlend)) + a.rhythmSquish*0.10) * a.sBeatAmp

	hairBeatAmt := 0.55*softBlend + 0.82*(1.0-softBlend)*(1.0-rockBlend) + 1.0*rockBlend
	hairSway := hairWave*hairBeatAmt*a.sBeatAmp + math.Sin(now*1.50)*0.18*a.sIdleAmp

	haloFloat := math.Sin(now*1.6) * 0.22
	haloPlayAmt := 0.55*softBlend + 0.65*(1.0-softBlend)*(1.0-rockBlend) + 0.75*rockBlend
	haloSway := headWave*haloPlayAmt*a.sBeatAmp + haloFloat*(a.sBeatAmp+0.85*a.sIdleAmp+0.35*a.sSleepPoseAmp)

	// 2) Awake idle relaxed daydream micro-sway
	headRoll += math.Sin(now*0.75) * 0.055 * a.sIdleAmp
	headYaw += math.Sin(now*0.42) * 0.05 * a.sIdleAmp

	// 3) Sleepy gentle head droop
	headPitch += 0.28 * a.sSleepPoseAmp
	headRoll -= 0.15 * a.sSleepPoseAmp

	// Direct gestures
	if a.headPressed || a.patting || now < a.autoPatUntil {
		headRoll += a.patLean * 0.42
		headYaw += a.patLean * 0.25
		sq := Clamp(a.squish, 0, 1.1)
		headPitch += 0.22 * sq
		bodyPitch += 0.18 * sq
	}
	if a.dragging {
		headRoll -= a.dragVx * 0.5
		bodyRoll -= a.dragVx * 0.65
	}
	pokeAge := (now - a.pokeAt) / 0.45
	if pokeAge >= 0 && pokeAge < 1 {
		env := math.Exp(-4.5 * pokeAge)
		bodyPitch += env * math.Cos(math.Pi*2.5*pokeAge) * 0.65
		headPitch += env * math.Cos(math.Pi*2.5*pokeAge) * 0.42
		bodyRoll += a.pokeDir * env * math.Sin(math.Pi*3.0*pokeAge) * 0.48
	}
	landAge := (now - a.landAt) / 0.42
	if landAge >= 0 && landAge < 1 {
		env := math.Exp(-4.8*landAge) * math.Cos(math.Pi*2.0*landAge)
		bodyPitch += env * 0.5
		headPitch += env * 0.35
	}

	// 2nd-order smoothDamp on all pose channels
	a.sHeadYaw = SmoothDamp(a.sHeadYaw, Clamp(headYaw, -1, 1), &a.vHeadYaw, 0.12, dt)
	a.sHeadPitch = SmoothDamp(a.sHeadPitch, Clamp(headPitch, -1, 1), &a.vHeadPitch, 0.075, dt)
	a.sHeadRoll = SmoothDamp(a.sHeadRoll, Clamp(headRoll, -1, 1), &a.vHeadRoll, 0.075, dt)
	a.sBodyYaw = SmoothDamp(a.sBodyYaw, Clamp(bodyYaw, -1, 1), &a.vBodyYaw, 0.12, dt)
	a.sBodyPitch = SmoothDamp(a.sBodyPitch, Clamp(bodyPitch, -1, 1), &a.vBodyPitch, 0.075, dt)
	a.sBodyRoll = SmoothDamp(a.sBodyRoll, Clamp(bodyRoll, -1, 1), &a.vBodyRoll, 0.075, dt)
	a.sPupilX = SmoothDamp(a.sPupilX, Clamp(a.ptrCX*0.95, -1, 1), &a.vPupilX, 0.08, dt)
	a.sPupilY = SmoothDamp(a.sPupilY, Clamp(a.ptrCY*0.85, -1, 1), &a.vPupilY, 0.08, dt)
	a.sBreath = SmoothDamp(a.sBreath, breath, &a.vBreath, 0.065, dt)
	a.sHairSway = SmoothDamp(a.sHairSway, Clamp(hairSway, -1, 1), &a.vHairSway, 0.065, dt)
	a.sHaloSway = SmoothDamp(a.sHaloSway, Clamp(haloSway, -1, 1), &a.vHaloSway, 0.14, dt)
	a.sMouthOpen = SmoothDamp(a.sMouthOpen, 0, &a.vMouthOpen, 0.06, dt)

	// Music note riseFade channel
	musicOn := a.stage == StagePlaying && targetExpr != "sleepy"
	if musicOn {
		a.musicT = Clamp(a.musicT+dt/0.38, 0, 1)
	} else {
		a.musicT = Clamp(a.musicT-dt/0.38, 0, 1)
	}
	musicActive := Smoothstep(0, 1, a.musicT)
	noteSpeed := 0.70*softBlend + 1.0*(1.0-softBlend)*(1.0-rockBlend) + 1.32*rockBlend
	if musicOn {
		if a.musicAlpha < 0.01 {
			a.musicElapsed = 0
		}
		a.musicElapsed += dt * noteSpeed
		a.musicAlpha = math.Min(1.0, a.musicAlpha+dt/0.32)
	} else {
		if a.musicAlpha > 0.005 {
			a.musicElapsed += dt * noteSpeed
			a.musicAlpha = math.Max(0.0, a.musicAlpha-dt/0.32)
		} else {
			a.musicAlpha = 0
			a.musicElapsed = 0
		}
	}

	mouthSmile := 0.0
	if expr == "happy" {
		mouthSmile = 0.5
	}

	// Adaptive FPS for low idle CPU/GPU footprint
	targetFPS := float32(12)
	if a.stage == StagePlaying || interacting || a.exprTrans.phase != "idle" ||
		math.Abs(a.squish) > 0.01 || math.Abs(a.squishVel) > 0.05 ||
		math.Abs(a.rhythmSquish) > 0.01 || a.musicAlpha > 0.01 {
		targetFPS = 30
	} else if a.stage == StageIdle {
		targetFPS = 15
	}

	return FrameState{
		Stage:      a.stage,
		Expression: expr,
		Pose: Pose{
			Expression:  expr,
			HeadYaw:     a.sHeadYaw,
			HeadPitch:   a.sHeadPitch,
			HeadRoll:    a.sHeadRoll,
			BodyYaw:     a.sBodyYaw,
			BodyPitch:   a.sBodyPitch,
			BodyRoll:    a.sBodyRoll,
			PupilX:      a.sPupilX,
			PupilY:      a.sPupilY,
			EyeBlinkL:   blink,
			EyeBlinkR:   blink,
			MouthOpen:   a.sMouthOpen,
			MouthSmile:  mouthSmile,
			Breath:      a.sBreath,
			MusicActive: musicActive,
			HairSway:    a.sHairSway,
			HaloSway:    a.sHaloSway,
		},
		FX: FrameFX{
			Sleep:      FloatChannel{Elapsed: a.sleepElapsed, Alpha: a.sleepAlpha},
			Music:      FloatChannel{Elapsed: a.musicElapsed, Alpha: a.musicAlpha},
			BlushAlpha: a.blushAlpha,
			ExprSquash: exprBlink,
		},
		SquishSX:  squishSX,
		SquishSY:  squishSY,
		HopY:      hopY,
		TargetFPS: targetFPS,
	}
}

func mod1(x float64) float64 {
	m := math.Mod(x, 1.0)
	if m < 0 {
		m += 1.0
	}
	return m
}
