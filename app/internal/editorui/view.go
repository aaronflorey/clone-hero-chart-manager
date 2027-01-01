package editorui

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	mygoaudio "github.com/auron-labs/mygo/audio"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editor"
)

// shell is what the view asks of the window around it.
type shell interface {
	// pick asks for a song folder or a notes file, "" when canceled.
	pick(folder bool, done func(path string))
	// confirm asks a yes or no question.
	confirm(message, detail, yes string, done func(bool))
	// report shows an error.
	report(message string, err error)
	// setTitle names the window.
	setTitle(title string)
	// close closes the window, asking about unsaved changes.
	close()
}

// view is one editor window.
type view struct {
	shell shell
	// current is the chart being edited, nil for none.
	current *ui.Signal[*session]
	// doc is the view state of current, once shown.
	doc *doc
	// rate is the playback speed.
	rate *ui.Signal[string]
	// ctx is the window's, once the view is made.
	ctx *ui.Context
}

func newView(sh shell) *view {
	return &view{shell: sh, current: ui.NewSignal[*session](nil), rate: ui.NewSignal("100%")}
}

// modified reports whether closing would lose work.
func (v *view) modified() bool {
	sess := v.current.Peek()
	return sess != nil && sess.modified()
}

func (v *view) title() {
	sess := v.current.Peek()
	title := "Chart Editor"
	if sess != nil {
		title = sess.title() + " - " + title
		if sess.modified() {
			title = "• " + title
		}
	}
	v.shell.setTitle(title)
}

// open shows another chart, after asking to drop unsaved changes.
func (v *view) open(path string) {
	load := func() {
		sess, err := openSession(path)
		if err != nil {
			v.shell.report("Cannot open this chart", err)
			return
		}
		v.current.Set(sess)
		v.title()
	}
	if !v.modified() {
		load()
		return
	}
	v.shell.confirm("Discard unsaved changes?", "The open chart has changes that are not saved.", "Discard", func(yes bool) {
		if yes {
			load()
		}
	})
}

// save writes the open chart and then calls then, if it was written.
func (v *view) save(overwrite bool, then func()) {
	sess := v.current.Peek()
	if sess == nil {
		return
	}
	err := sess.save(overwrite)
	if errors.Is(err, errChangedOnDisk) {
		v.shell.confirm("Overwrite the chart on disk?",
			"Another program changed it since it was opened. Saving replaces those changes.", "Overwrite",
			func(yes bool) {
				if yes {
					v.save(true, then)
				}
			})
		return
	}
	if err != nil {
		slog.Error("save chart", "path", sess.path, "error", err)
		v.shell.report("Cannot save the chart", err)
		return
	}
	v.title()
	v.ctx.Toast("Saved " + filepath.Base(sess.path))
	v.doc.changed()
	if then != nil {
		then()
	}
}

func (v *view) build() {
	v.ctx = ui.Current()
	v.ctx.SetTheme(theme())
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).
		OnFileDrop(func(files []string) {
			if len(files) > 0 {
				v.open(files[0])
			}
		}).
		Children(func() {
			ui.DynamicOn(v.current.Get, func(sess *session) {
				v.doc = nil
				if sess == nil {
					v.welcome()
					return
				}
				d := newDoc(sess)
				v.doc = d
				d.player.setSpeed(rateOf(v.rate.Peek()))
				d.loop = ui.OnFrame(func(ui.Frame) bool { return d.frame() })
				ui.OnCleanup(d.player.close)
				loadWaveform(d)
				v.editorScreen(d)
			})
		})
}

func (v *view) openButtons() {
	ui.Button("Open song folder…").KeepFocus().OnClick(func() { v.shell.pick(true, v.open) })
	ui.Button("Open chart file…").KeepFocus().OnClick(func() { v.shell.pick(false, v.open) })
}

func (v *view) welcome() {
	ui.Shortcut(ui.Cmd, ui.KeyO, func() { v.shell.pick(true, v.open) })
	ui.Shortcut(ui.Cmd, ui.KeyW, v.shell.close)
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
		ui.Text("Chart Editor").Style(s.FontSize(26), s.FontWeight(s.Bold))
		ui.Text("Open a song folder or a notes.chart / notes.mid, or drop one here.").Style(s.TextColor(colorDim))
		ui.Text("A folder with only audio starts a new chart.").Style(s.TextColor(colorDim))
		ui.Row().Style(s.Gap(8), s.PaddingTop(8)).Children(v.openButtons)
	})
}

func instrumentNames() []string {
	var out []string
	for _, i := range chart.Instruments {
		out = append(out, i.String())
	}
	return out
}

var rates = []string{"25%", "50%", "75%", "100%", "125%", "150%"}

func rateOf(rate string) float64 {
	n, err := strconv.Atoi(strings.TrimSuffix(rate, "%"))
	if err != nil || n <= 0 {
		return 1
	}
	return float64(n) / 100
}

// toolButton is a button that leaves the keyboard on the grid.
func toolButton(label, tip string, run func()) ui.Element {
	return ui.Button(label).KeepFocus().Tooltip(tip).OnClick(run)
}

func (v *view) editorScreen(d *doc) {
	grid := &roll{d: d}
	road := &highway{d: d}

	// Every edit goes through here, to redraw and mark the title.
	edit := func(fn func()) func() {
		return func() {
			fn()
			d.changed()
			v.title()
		}
	}
	v.shortcuts(d, grid, edit)
	// Edits made with the pointer come through changed alone.
	ui.Watch(d.rev.Get, func(int, int) { v.title() })

	v.toolbar(d, edit)
	ui.Divider()

	side := ui.NewSignal[float32](320)
	ui.Row().Style(s.Grow(1), s.Align(s.Stretch), s.MinHeight(0)).Children(func() {
		ui.Split(side, func() {
			var board ui.Element
			ui.Box().Ref(&board).Label("Highway").Style(s.Grow(1)).Draw(road.draw)
			ui.Effect(func() {
				d.rev.Get()
				d.pos.Get()
				d.playing.Get()
				board.Repaint()
			})
		}, func() {
			var notes ui.Element
			ui.Box().Ref(&notes).Label("Note grid").Style(s.Grow(1)).Focusable().AutoFocus().
				Draw(grid.draw).OnPointer(grid.pointer).OnScroll(grid.scroll)
			ui.Effect(func() {
				d.rev.Get()
				d.pos.Get()
				d.zoom.Get()
				d.snap.Get()
				notes.Repaint()
			})
		}).Style(s.Grow(1), s.MinWidth(0))
		ui.Divider()
		v.inspector(d, edit)
	})
	ui.Divider()
	v.transport(d)
}

func (v *view) toolbar(d *doc, edit func(func()) func()) {
	instrument := ui.NewSignal(d.ed.Track.Instrument.String())
	difficulty := ui.NewSignal(int(d.ed.Track.Difficulty))
	ui.Watch(func() chart.TrackID {
		id := chart.TrackID{Instrument: d.ed.Track.Instrument, Difficulty: chart.Difficulty(difficulty.Get())}
		for _, i := range chart.Instruments {
			if i.String() == instrument.Get() {
				id.Instrument = i
			}
		}
		return id
	}, func(id, _ chart.TrackID) {
		d.ed.SetTrack(id)
		d.changed()
	})

	ui.Row().Style(s.Gap(8), s.Padding(8), s.Align(s.Center), s.Background(colorSide)).Children(func() {
		v.openButtons()
		ui.PrimaryButton("Save").KeepFocus().Tooltip("Save (" + ui.ShortcutText(ui.Cmd, ui.KeyS) + ")").
			Disabled(func() bool { d.rev.Get(); return !d.modified() }).
			OnClick(func() { v.save(false, nil) })
		toolButton("Undo", ui.ShortcutText(ui.Cmd, ui.KeyZ), edit(d.ed.Undo)).
			Disabled(func() bool { d.rev.Get(); return !d.ed.CanUndo() })
		toolButton("Redo", ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyZ), edit(d.ed.Redo)).
			Disabled(func() bool { d.rev.Get(); return !d.ed.CanRedo() })
		ui.Spacer()
		ui.Select(instrument, instrumentNames()).Label("Instrument").Style(s.Width(150))
		ui.Segmented(difficulty, "Easy", "Medium", "Hard", "Expert").Label("Difficulty").
			Disabled(func() bool { return instrument.Get() == chart.Vocals.String() })
		ui.Text("Snap").Style(s.TextColor(colorDim))
		ui.Select(d.snap, snaps).Label("Snap").Style(s.Width(84))
	})
}

func (v *view) transport(d *doc) {
	clicks := ui.NewSignal("No clicks")
	names := []string{"No clicks", "Note clicks", "Metronome"}
	ui.Watch(func() string { return clicks.Get() }, func(name, _ string) {
		for i, n := range names {
			if n == name {
				d.clicks.Set(i)
				d.updateClicks()
			}
		}
	})
	ui.Watch(v.rate.Get, func(rate, _ string) { d.player.setSpeed(rateOf(rate)) })
	volume := ui.NewSignal(d.player.volume * 100)
	ui.Watch(volume.Get, func(value, _ float64) { d.player.setVolume(value / 100) })

	ui.Row().Style(s.Gap(10), s.Padding(8, 10), s.Align(s.Center), s.Background(colorSide)).Children(func() {
		toolButton("Start", "To the start (Home)", func() { d.seek(0) })
		ui.Button(func() string {
			if d.playing.Get() {
				return "Pause"
			}
			return "Play"
		}).KeepFocus().Tooltip("Space").Style(s.Width(72)).OnClick(d.togglePlay)
		ui.Text(func() string { d.rev.Get(); return d.position() }).Style(s.Width(150), s.NoWrap(true))

		// The whole song: its notes as a density strip, and where we are.
		var strip ui.Element
		ui.Box().Ref(&strip).Label("Song position").Style(s.Grow(1), s.Height(26), s.MinWidth(80)).
			Draw(func(p *ui.Painter, r ui.Rect) { drawStrip(d, p, r) }).
			OnPointer(func(ev ui.PointerEvent) {
				if (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove && dragging(ev)) && strip.Valid() {
					if b := strip.Bounds(); b.W > 0 {
						d.seek(float64(ev.X/b.W) * d.duration())
					}
				}
			})
		ui.Effect(func() {
			d.rev.Get()
			d.pos.Get()
			strip.Repaint()
		})

		ui.Select(v.rate, rates).Label("Speed").Style(s.Width(90))
		ui.Select(clicks, names).Label("Clicks").Style(s.Width(130))
		ui.Text("Volume").Style(s.TextColor(colorDim))
		ui.Slider(volume, 0, 100).Label("Volume").Style(s.Width(100))
	})
}

func drawStrip(d *doc, p *ui.Painter, r ui.Rect) {
	p.Fill(r, colorContent, 3)
	duration := d.duration()
	bins := make([]int, max(int(r.W/3), 1))
	timing := d.ed.Timing()
	most := 1
	for _, n := range d.ed.Notes() {
		i := min(int(timing.Seconds(float64(n.Tick))/duration*float64(len(bins))), len(bins)-1)
		bins[i]++
		most = max(most, bins[i])
	}
	for i, count := range bins {
		if count > 0 {
			h := max(float32(count)/float32(most)*(r.H-4), 2)
			p.Fill(ui.Rect{X: r.X + float32(i)*3, Y: r.Y + r.H - 2 - h, W: 2, H: h}, colorAccent.Alpha(0.6), 0)
		}
	}
	for _, sec := range d.ed.Song.Sections {
		x := r.X + float32(timing.Seconds(float64(sec.Tick))/duration)*r.W
		p.Line(x, r.Y, x, r.Y+r.H, 1, colorStrong)
	}
	x := r.X + float32(d.pos.Peek()/duration)*r.W
	p.Line(x, r.Y, x, r.Y+r.H, 2, colorWhite)
}

// heading names a part of the inspector.
func heading(label string) {
	ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colorDim), s.PaddingTop(10))
}

func buttonRow(children func()) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(children)
}

func (v *view) inspector(d *doc, edit func(func()) func()) {
	// The grid line at the position, where tempo and section changes go.
	cursor := ui.NewMemo(func() int64 {
		d.rev.Get()
		d.pos.Get()
		return d.cursor()
	})
	bpm := ui.NewSignal(120.0)
	beats := ui.NewSignal(4.0)
	unit := ui.NewSignal("4")
	section := ui.NewSignal("")
	// The fields follow the chart, and not while the user types in them.
	ui.Watch(func() float64 { d.rev.Get(); b, _ := d.ed.TempoAt(cursor.Get()); return b }, func(b, _ float64) { bpm.Set(b) })
	ui.Watch(func() chart.TimeSig { d.rev.Get(); _, sig := d.ed.TempoAt(cursor.Get()); return sig }, func(sig, _ chart.TimeSig) {
		beats.Set(float64(sig.Num))
		unit.Set(strconv.Itoa(sig.Den))
	})
	ui.Watch(func() string { d.rev.Get(); return d.ed.SectionAt(cursor.Get()) }, func(name, _ string) { section.Set(name) })

	selection := func() []chart.Note { d.rev.Get(); return d.ed.Selection() }
	none := func() bool { return len(selection()) == 0 }

	ui.ScrollView().Style(s.Width(232), s.NoShrink(true), s.Background(colorSide)).Children(func() {
		ui.Column().Style(s.Padding(12), s.Gap(6), s.Align(s.Stretch)).Children(func() {
			ui.Text(d.title()).Style(s.FontWeight(s.Bold))
			ui.Text(filepath.Base(d.path)).Style(s.FontSize(11), s.TextColor(colorDim))

			heading("SELECTION")
			ui.Text(func() string {
				d.rev.Get()
				if n := d.ed.SelectionSize(); n != 1 {
					return fmt.Sprintf("%d notes selected", n)
				}
				return "1 note selected"
			})
			ui.Dynamic(func() {
				d.rev.Get()
				switch {
				case d.ed.Vocals():
					v.vocalControls(d, edit)
				case d.ed.Track.Instrument == chart.Drums:
					buttonRow(func() {
						toolButton("Cymbal", "Cymbal or tom (C)", edit(d.ed.ToggleCymbal)).Disabled(none)
						toolButton("Accent", "A", edit(d.ed.ToggleAccent)).Disabled(none)
					})
					buttonRow(func() {
						toolButton("Ghost", "G", edit(d.ed.ToggleGhost)).Disabled(none)
						toolButton("2x kick", "Expert+ only (K)", edit(d.ed.ToggleDoubleKick)).Disabled(none)
					})
				default:
					buttonRow(func() {
						toolButton("HOPO", "Force HOPO (F)", edit(func() { d.ed.SetForce(chart.ForceHOPO) })).Disabled(none)
						toolButton("Strum", "Force strum", edit(func() { d.ed.SetForce(chart.ForceStrum) })).Disabled(none)
					})
					buttonRow(func() {
						toolButton("Auto", "Neither forced nor tapped", edit(func() { d.ed.SetForce(chart.ForceAuto) })).Disabled(none)
						toolButton("Tap", "T", edit(d.ed.ToggleTap)).Disabled(none)
					})
				}
			})
			ui.Dynamic(func() {
				d.rev.Get()
				if d.ed.Vocals() {
					return
				}
				buttonRow(func() {
					toolButton("Star power", "Over the selection, or remove (S)", edit(d.ed.TogglePhrase)).Disabled(none)
					toolButton("Solo", "Over the selection, or remove", edit(d.ed.ToggleSolo)).Disabled(none)
				})
			})

			heading("TEMPO AT CURSOR")
			buttonRow(func() {
				ui.NumberInput(bpm, editor.MinBPM, editor.MaxBPM, 1, ui.NumberInputOptions{KeepPrecision: true}).Label("BPM").Style(s.Grow(1))
				toolButton("Set", "Change the tempo from the cursor on", edit(func() { d.ed.SetTempo(cursor.Peek(), bpm.Peek()) }))
			})
			buttonRow(func() {
				ui.NumberInput(beats, 1, 32, 1).Label("Beats per measure").Style(s.Grow(1), s.MinWidth(0))
			})
			buttonRow(func() {
				ui.Text("over").Style(s.TextColor(colorDim))
				ui.Select(unit, []string{"2", "4", "8", "16"}).Label("Beat unit").Style(s.Grow(1), s.MinWidth(0))
				toolButton("Set", "Change the time signature from the cursor on", edit(func() {
					den, _ := strconv.Atoi(unit.Peek())
					d.ed.SetTimeSig(cursor.Peek(), int(beats.Peek()), den)
				}))
			})
			toolButton("Remove change here", "Removes the tempo and time signature changes at the cursor", edit(func() { d.ed.RemoveSync(cursor.Peek()) }))

			heading("SECTION AT CURSOR")
			setSection := edit(func() { d.ed.SetSection(cursor.Peek(), strings.TrimSpace(section.Peek())) })
			buttonRow(func() {
				ui.TextInput(section).Placeholder("Name").OnSubmit(setSection).Label("Section name").Style(s.Grow(1), s.MinWidth(0))
				toolButton("Set", "An empty name removes the section", setSection)
			})

			if len(d.player.stems) > 0 {
				heading("STEMS")
				for i, stem := range d.player.stems {
					on := ui.NewSignal(!stem.muted)
					ui.Checkbox(on, stem.name).OnChange(func() { d.player.mute(i, !on.Peek()) })
				}
			} else {
				heading("NO AUDIO IN THIS FOLDER")
			}

			heading("KEYS")
			ui.Text("Space play · ←→ step · ⇧ arrows move\n1–5 note at cursor, 0 open/kick\n[ ] sustain · Del remove · Esc deselect\nClick add · right click delete\nDrag move · drag tail sustain\nScroll seek · Ctrl scroll zoom").
				Style(s.FontSize(11), s.TextColor(colorDim))
		})
	})
}

func (v *view) vocalControls(d *doc, edit func(func()) func()) {
	lyric := ui.NewSignal("")
	if sel := d.ed.Selection(); len(sel) == 1 {
		lyric.Set(sel[0].Lyric)
	}
	apply := edit(func() { d.ed.SetLyric(strings.TrimSpace(lyric.Peek())) })
	buttonRow(func() {
		ui.TextInput(lyric).Placeholder("Lyric").OnSubmit(apply).Label("Lyric").Style(s.Grow(1), s.MinWidth(0))
		toolButton("Set", "The syllable of the selected notes", apply)
	})
	toolButton("Phrase", "A sung line over the selection, or remove (S)", edit(d.ed.TogglePhrase))
}

func (v *view) shortcuts(d *doc, grid *roll, edit func(func()) func()) {
	ui.Shortcut(ui.Cmd, ui.KeyS, func() { v.save(false, nil) })
	ui.Shortcut(ui.Cmd, ui.KeyO, func() { v.shell.pick(true, v.open) })
	ui.Shortcut(ui.Cmd, ui.KeyW, v.shell.close)
	ui.Shortcut(ui.Cmd, ui.KeyZ, edit(d.ed.Undo))
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ, edit(d.ed.Redo))
	ui.Shortcut(ui.Cmd, ui.KeyY, edit(d.ed.Redo))
	ui.Shortcut(ui.Cmd, ui.KeyA, edit(d.ed.SelectAll))
	ui.Shortcut(ui.Cmd, ui.KeyC, func() { d.ed.Copy() })
	ui.Shortcut(ui.Cmd, ui.KeyX, edit(func() {
		if d.ed.SelectionSize() > 0 {
			d.ed.Copy()
			d.ed.DeleteSelection()
		}
	}))
	ui.Shortcut(ui.Cmd, ui.KeyV, edit(func() { d.ed.Paste(d.cursor()) }))
	ui.Shortcut(0, ui.KeySpace, d.togglePlay)
	ui.Shortcut(0, ui.KeyHome, func() { d.seek(0) })
	ui.Shortcut(0, ui.KeyEnd, func() { d.seek(d.ed.Timing().Seconds(float64(d.end))) })
	ui.Shortcut(0, ui.KeyLeft, func() { d.stepBy(-1) })
	ui.Shortcut(0, ui.KeyRight, func() { d.stepBy(1) })
	move := func(ticks int64, rows int) func() {
		return edit(func() { d.ed.Move(ticks*d.step(), rows, grid.laneOrder()) })
	}
	ui.Shortcut(ui.Shift, ui.KeyLeft, move(-1, 0))
	ui.Shortcut(ui.Shift, ui.KeyRight, move(1, 0))
	ui.Shortcut(ui.Shift, ui.KeyUp, move(0, -1))
	ui.Shortcut(ui.Shift, ui.KeyDown, move(0, 1))
	ui.Shortcut(0, ui.KeyDelete, edit(d.ed.DeleteSelection))
	ui.Shortcut(0, ui.KeyBackspace, edit(d.ed.DeleteSelection))
	ui.Shortcut(0, ui.KeyEscape, edit(func() { d.ed.Select(nil, false) }))
	ui.Shortcut(0, ui.KeyBracketLeft, edit(func() { d.ed.Stretch(-d.step()) }))
	ui.Shortcut(0, ui.KeyBracketRight, edit(func() { d.ed.Stretch(d.step()) }))
	ui.Shortcut(0, ui.KeyEqual, func() { d.zoom.Set(min(d.zoom.Peek()*1.25, 1600)) })
	ui.Shortcut(0, ui.KeyMinus, func() { d.zoom.Set(max(d.zoom.Peek()/1.25, 40)) })

	ui.Shortcut(0, ui.KeyF, edit(func() {
		// Cycles through forced HOPO, forced strum and neither.
		if sel := d.ed.Selection(); len(sel) > 0 && !d.ed.Vocals() && d.ed.Track.Instrument.Fretted() {
			d.ed.SetForce((sel[0].Force + 1) % 3)
		}
	}))
	only := func(applies func() bool, fn func()) func() {
		return edit(func() {
			if applies() {
				fn()
			}
		})
	}
	fretted := func() bool { return d.ed.Track.Instrument.Fretted() }
	drums := func() bool { return d.ed.Track.Instrument == chart.Drums }
	ui.Shortcut(0, ui.KeyT, only(fretted, d.ed.ToggleTap))
	ui.Shortcut(0, ui.KeyS, edit(d.ed.TogglePhrase))
	ui.Shortcut(0, ui.KeyC, only(drums, d.ed.ToggleCymbal))
	ui.Shortcut(0, ui.KeyA, only(drums, d.ed.ToggleAccent))
	ui.Shortcut(0, ui.KeyG, only(drums, d.ed.ToggleGhost))
	ui.Shortcut(0, ui.KeyK, only(drums, d.ed.ToggleDoubleKick))

	// The number keys place or remove a note at the cursor.
	toggle := func(want int) func() {
		return edit(func() {
			if d.ed.Vocals() {
				return
			}
			key := editor.Key{Tick: d.cursor(), Lane: want}
			if _, ok := d.ed.Find(key); ok {
				d.ed.Delete(key)
				return
			}
			d.ed.Add(chart.Note{
				Tick: key.Tick, Lane: want,
				Cymbal: d.ed.Track.Instrument == chart.Drums && !d.fiveLane && want >= 2 && want <= 4,
			})
		})
	}
	for n, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6} {
		ui.Shortcut(0, key, func() {
			// On drums the keys are the pads, from the snare.
			lane, i := n, d.ed.Track.Instrument
			if i == chart.Drums {
				lane = n + 1
				if lane > 4 && !(lane == 5 && d.fiveLane) {
					return
				}
			}
			if lane > 4 && !i.GHL() && i != chart.Drums {
				return
			}
			toggle(lane)()
		})
	}
	ui.Shortcut(0, ui.Key0, func() {
		if d.ed.Track.Instrument == chart.Drums {
			toggle(chart.LaneKick)()
			return
		}
		toggle(chart.LaneOpen)()
	})
}

// loadWaveform reads the peaks of the longest stem off the main thread.
func loadWaveform(d *doc) {
	var longest *stem
	for _, s := range d.player.stems {
		// song.ogg and the like hold the whole mix.
		if strings.HasPrefix(strings.ToLower(s.name), "song.") {
			longest = s
			break
		}
		if longest == nil || s.player.Duration() > longest.player.Duration() {
			longest = s
		}
	}
	if longest == nil {
		return
	}
	path, c := filepath.Join(d.folder, longest.name), ui.Current()
	go func() {
		peaks, err := readPeaks(path)
		if err != nil {
			slog.Warn("read waveform", "path", path, "error", err)
			return
		}
		c.Post(func() {
			d.waveform = peaks
			d.changed()
		})
	}()
}

func readPeaks(path string) ([]mygoaudio.Peak, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	decoder, err := audio.NewDecoder(f, strings.ToLower(filepath.Ext(path)))
	if err != nil {
		return nil, err
	}
	peaks, _, err := mygoaudio.ReadPeaks(safeDecoder{decoder}, max(decoder.SampleRate()/peaksPerSecond, 1))
	return peaks, err
}

// dragging reports whether a pointer moves with its primary button down.
func dragging(ev ui.PointerEvent) bool { return ev.Button == 0 && ev.Pressure > 0 }
