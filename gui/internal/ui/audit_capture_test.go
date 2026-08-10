package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	music2bb "github.com/bagags/music2bb-go"
	"github.com/bagags/music2bb-go/m2bb-gui/internal/state"
)

func TestAuditCapture(t *testing.T) {
	dir := os.Getenv("MUSIC2BB_GUI_AUDIT_DIR")
	if dir == "" {
		t.Skip("MUSIC2BB_GUI_AUDIT_DIR is not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	window, err := headless.NewWindow(1240, 800)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Release()

	engine, err := music2bb.New(music2bb.Config{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	app := New(nil, engine, "audit")
	configDir, _ := engine.PersistentStatePaths()
	profileStore, err := state.NewProfileStore(configDir)
	if err != nil {
		t.Fatal(err)
	}
	app.profiles, err = profileStore.List()
	if err != nil {
		t.Fatal(err)
	}
	app.profileClicks = make([]widget.Clickable, len(app.profiles))
	for index, name := range []string{"convert", "account", "favorites", "browser", "profiles", "storage", "about"} {
		app.activeTab = index
		var operations op.Ops
		context := layout.Context{
			Constraints: layout.Exact(image.Pt(1240, 800)),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Now:         time.Now(),
			Ops:         &operations,
		}
		app.layout(context)
		if err := window.Frame(&operations); err != nil {
			t.Fatal(err)
		}
		capture := image.NewRGBA(image.Rect(0, 0, 1240, 800))
		if err := window.Screenshot(capture); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, capture); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
