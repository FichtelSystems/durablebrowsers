package page

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func quickWatch(t *testing.T) {
	t.Helper()
	old, oldWait := watchPause, waitPause
	watchPause, waitPause = 5*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { watchPause, waitPause = old, oldWait })
}

// grey is a JPEG of one grey level.
func grey(t *testing.T, level uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = level
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func labels(log *WatchLog) []string {
	var out []string
	for i := 0; ; i++ {
		f, ok := log.Frame(i)
		if !ok {
			return out
		}
		out = append(out, f.Label())
	}
}

// A video watched to its end: it is started, its pictures are labelled with its time, the watch ends when it does, and the sheet is one picture.
func TestFollowMediaToItsEnd(t *testing.T) {
	quickWatch(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Edit("T0", func(tab *cdptest.Tab) { tab.Media = &cdptest.Media{Duration: 3, Step: 0.05, Paused: true} })
	var log WatchLog
	if err := p.Follow(ctx, WatchOptions{Ended: true, Play: true}, &log); err != nil {
		t.Fatal(err)
	}
	s := log.State()
	if !s.Done || s.Ended != "the media ended" || s.Media == nil || !s.Media.Ended || s.Media.Duration != 3 {
		t.Fatalf("%+v %+v", s, s.Media)
	}
	if !s.MediaEvery || s.Every != 250*time.Millisecond {
		t.Errorf("every %v of the media's time: %v", s.Every, s.MediaEvery)
	}
	got := labels(&log)
	if len(got) < 12 || !strings.HasPrefix(got[0], "0:00.") || got[len(got)-1] != "0:03.0" {
		t.Errorf("labels %q", got)
	}
	if !strings.HasSuffix(s.Media.String(), " to 0:03.0 of 0:03.0, ended") {
		t.Errorf("media %q", s.Media)
	}
	b.Edit("T0", func(tab *cdptest.Tab) {
		if tab.Media.Plays != 1 {
			t.Errorf("played %d times", tab.Media.Plays)
		}
	})
	sheet, err := log.Sheet()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(sheet)); err != nil {
		t.Fatal(err)
	}
}

// A text that appears ends the watch at once, with a last picture.
func TestFollowUntilText(t *testing.T) {
	quickWatch(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.SetTree(waitPage("Building"))
	go func() {
		time.Sleep(150 * time.Millisecond)
		b.SetTree(waitPage("Build finished"))
	}()
	var log WatchLog
	if err := p.Follow(ctx, WatchOptions{Text: "build finished", Every: 250 * time.Millisecond, Limit: 5 * time.Second}, &log); err != nil {
		t.Fatal(err)
	}
	s := log.State()
	if s.Ended != `text "build finished" appeared` || s.Elapsed < 140*time.Millisecond || s.Elapsed > 2*time.Second {
		t.Fatalf("%+v", s)
	}
	if s.Frames < 2 || s.Media != nil {
		t.Errorf("%d frames, media %v", s.Frames, s.Media)
	}
}

// Without a condition the limit ends it; the change between two pictures in a row is measured, and the most change comes first.
func TestFollowLimitAndMoments(t *testing.T) {
	quickWatch(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	dark, light := grey(t, 20), grey(t, 230)
	b.Edit("T0", func(tab *cdptest.Tab) { tab.Shots = [][]byte{dark, dark, light} })
	var log WatchLog
	if err := p.Follow(ctx, WatchOptions{Every: 250 * time.Millisecond, Limit: 600 * time.Millisecond}, &log); err != nil {
		t.Fatal(err)
	}
	s := log.State()
	if s.Ended != "the time limit of 0.6 s" || s.Frames != 4 {
		t.Fatalf("%+v %q", s, labels(&log))
	}
	if len(s.Moments) != 1 || s.Moments[0].Change != 100 || s.Moments[0].From.At < 250*time.Millisecond || s.Moments[0].To.At < 500*time.Millisecond {
		t.Errorf("moments %v", s.Moments)
	}
}

// A watch that is stopped answers as if a condition held; one that is ended otherwise (the session closed) is the error.
func TestFollowStoppedAndInterrupted(t *testing.T) {
	quickWatch(t)
	_, _, p := fakePage(t, cdptest.NoFrame)
	for _, cause := range []error{ErrWatchStopped, errors.New("closed")} {
		ctx, cancel := context.WithCancelCause(context.Background())
		time.AfterFunc(60*time.Millisecond, func() { cancel(cause) })
		var log WatchLog
		err := p.Follow(ctx, WatchOptions{Limit: time.Minute}, &log)
		s := log.State()
		if cause == ErrWatchStopped {
			if err != nil || s.Ended != "stopped by browser_watch" || s.Frames != 2 {
				t.Errorf("stopped: %v %+v", err, s)
			}
			continue
		}
		if err != cause || s.Done {
			t.Errorf("interrupted: %v %+v", err, s)
		}
	}
}

// Points of the media's time take a picture each as the media passes them; a rate asked for is the page's again at the end.
func TestFollowMediaPointsAndRate(t *testing.T) {
	quickWatch(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Edit("T0", func(tab *cdptest.Tab) { tab.Media = &cdptest.Media{Duration: 10, Step: 0.1} })
	var log WatchLog
	o := WatchOptions{At: []MediaPoint{{Value: 50, Percent: true}, {Value: 2.5}}, Rate: 2}
	if err := p.Follow(ctx, o, &log); err != nil {
		t.Fatal(err)
	}
	s := log.State()
	got := labels(&log)
	// The first, then one at 2.5 s and one at 50 %; the watch ends after the last.
	if len(got) != 3 || !strings.HasPrefix(got[1], "0:02.") || !strings.HasPrefix(got[2], "0:05.") || s.Ended != "the media passed the last point of at" {
		t.Errorf("labels %q, %+v", got, s)
	}
	b.Edit("T0", func(tab *cdptest.Tab) {
		if len(tab.Media.Rates) != 2 || tab.Media.Rates[0] != 2 || tab.Media.Rates[1] != 1 {
			t.Errorf("rates %v", tab.Media.Rates)
		}
	})
	if !strings.Contains(strings.Join(s.Notes, "\n"), "back at 1x") {
		t.Errorf("notes %q", s.Notes)
	}
}

func TestFollowRefusesWhatCannotWork(t *testing.T) {
	quickWatch(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	var log WatchLog
	if err := p.Follow(ctx, WatchOptions{Ended: true}, &log); err == nil || !strings.Contains(err.Error(), "no video or audio") {
		t.Errorf("no media: %v", err)
	}
	b.Edit("T0", func(tab *cdptest.Tab) { tab.Media = &cdptest.Media{Duration: -1, Step: 0.1} })
	if err := p.Follow(ctx, WatchOptions{At: []MediaPoint{{Value: 25, Percent: true}}}, &log); err == nil || !strings.Contains(err.Error(), "duration is not known") {
		t.Errorf("a stream: %v", err)
	}
	for _, o := range []WatchOptions{
		{Every: time.Millisecond},
		{Every: time.Second, At: []MediaPoint{{Value: 1}}},
		{Rate: 40},
		{Limit: time.Hour},
		{At: []MediaPoint{{Value: 120, Percent: true}}},
	} {
		if err := o.Check(); err == nil {
			t.Errorf("%+v passed", o)
		}
	}
}

// Past MaxWatchFrames every second picture goes and the time between two doubles; the first and the last stay.
func TestWatchLogThins(t *testing.T) {
	log := WatchLog{every: time.Second}
	for i := 0; i <= MaxWatchFrames; i++ {
		log.add(WatchFrame{At: time.Duration(i) * time.Second}, 0, i > 0)
	}
	s := log.State()
	if s.Frames != MaxWatchFrames/2+1 || s.Every != 2*time.Second || !s.Thinned {
		t.Fatalf("%+v", s)
	}
	if f, _ := log.Frame(s.Frames - 1); f.At != MaxWatchFrames*time.Second {
		t.Errorf("the last is %v", f.At)
	}
}

// The grid keeps every frame under its label and fits the sheet's bounds.
func TestGridFits(t *testing.T) {
	var frames []Frame
	pic := func(c color.Gray) []byte {
		img := image.NewGray(image.Rect(0, 0, 640, 360))
		for i := range img.Pix {
			img.Pix[i] = c.Y
		}
		var b bytes.Buffer
		_ = jpeg.Encode(&b, img, nil)
		return b.Bytes()
	}
	for i := range 30 {
		frames = append(frames, Frame{Label: MediaClock(float64(i)), Width: 1280, JPEG: pic(color.Gray{Y: uint8(i * 8)})})
	}
	out, err := Grid(frames, 5)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width > gridMaxWidth || cfg.Height > gridMaxHeight || cfg.Width < 1000 {
		t.Errorf("%+v %v", cfg, err)
	}
}

func TestMediaClock(t *testing.T) {
	for in, want := range map[float64]string{0: "0:00.0", 8.54: "0:08.5", 62.5: "1:02.5", 3600: "60:00.0", -1: "?"} {
		if got := MediaClock(in); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}
