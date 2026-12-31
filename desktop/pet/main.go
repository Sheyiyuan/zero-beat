package main

import (
	_ "embed"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/egoist/mygo"

	"zero-beat-pet/coreclient"
	"zero-beat-pet/puppet"
)

//go:embed assets/zero.puppet.json
var embeddedRigJSON []byte

//go:embed assets/appicon.png
var embeddedAppIconPNG []byte

func main() {
	configureLinuxDisplayEnv()

	rigFlag := flag.String("rig", "", "Optional override path to zero.puppet.json")
	socketFlag := flag.String("socket", "", "Optional override path to Zero Core control.sock")
	sizeFlag := flag.Int("size", 0, "Optional initial pet size (120, 168, or 224)")
	vibeFlag := flag.String("vibe", "", "Optional initial vibe mode (auto, soft, pop, rock)")
	flag.Parse()

	var (
		model *puppet.Model
		err   error
	)
	if *rigFlag != "" {
		model, err = puppet.LoadModelFile(*rigFlag)
	} else {
		model, err = puppet.ParseModel(embeddedRigJSON)
	}
	if err != nil {
		log.Fatalf("zero-pet: failed to load puppet rig: %v", err)
	}

	cfgPath := ConfigPath()
	cfg := LoadConfig(cfgPath)
	if *sizeFlag != 0 {
		cfg.Size = *sizeFlag
	}
	if *vibeFlag != "" {
		cfg.VibeMode = puppet.VibeMode(*vibeFlag)
	}
	cfg.Normalize()

	client := coreclient.New(*socketFlag)
	app, err := NewPetApp(cfg, cfgPath, model, client, embeddedAppIconPNG)
	if err != nil {
		log.Fatalf("zero-pet: failed to initialize pet app: %v", err)
	}

	// Cleanly handle SIGINT/SIGTERM: cancel background work & stop `parec` immediately,
	// then ask MyGo to quit so window/tray/config teardown runs once on the main UI thread.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		app.RequestStop()
		mygo.App.Quit()
	}()

	err = app.Run()
	app.Shutdown()
	if err != nil {
		log.Fatalf("zero-pet: runtime error: %v", err)
	}
}
