package keymap

import (
	tea "charm.land/bubbletea/v2"
	core "github.com/sheyiyuan/zero-beat/core/keymap"
)

type Action = core.Action
type Keymap struct{ *core.Keymap }

var Defaults = core.Defaults

const (
	Quit             = core.Quit
	HelpPopup        = core.HelpPopup
	HelpPage         = core.HelpPage
	Login            = core.Login
	LocalSearch      = core.LocalSearch
	Search           = core.Search
	QueueView        = core.QueueView
	LyricsView       = core.LyricsView
	Comments         = core.Comments
	Related          = core.Related
	Profiles         = core.Profiles
	CommentAuthor    = core.CommentAuthor
	PlayPause        = core.PlayPause
	Next             = core.Next
	Previous         = core.Previous
	Restart          = core.Restart
	SeekBack1        = core.SeekBack1
	SeekBack5        = core.SeekBack5
	SeekFwd5         = core.SeekFwd5
	SeekFwd10        = core.SeekFwd10
	VolumeDown       = core.VolumeDown
	VolumeUp         = core.VolumeUp
	CompDown         = core.CompDown
	CompUp           = core.CompUp
	SongCompDown     = core.SongCompDown
	SongCompUp       = core.SongCompUp
	Mode             = core.Mode
	Mute             = core.Mute
	Quality          = core.Quality
	Sleep            = core.Sleep
	OffsetDown       = core.OffsetDown
	OffsetUp         = core.OffsetUp
	OffsetReset      = core.OffsetReset
	Up               = core.Up
	Down             = core.Down
	Left             = core.Left
	Right            = core.Right
	Top              = core.Top
	Bottom           = core.Bottom
	PageUp           = core.PageUp
	PageDown         = core.PageDown
	PlaySelected     = core.PlaySelected
	Select           = core.Select
	SelectAll        = core.SelectAll
	Download         = core.Download
	DownloadSelected = core.DownloadSelected
	AddPlaylist      = core.AddPlaylist
	MergePlaylist    = core.MergePlaylist
	Enqueue          = core.Enqueue
	PlayNext         = core.PlayNext
	Remove           = core.Remove
	Delete           = core.Delete
	Rename           = core.Rename
	New              = core.New
	Folders          = core.Folders
	Downloads        = core.Downloads
	MixEdit          = core.MixEdit
	EditClip         = core.EditClip
	BindLyrics       = core.BindLyrics
	ClipSetStart     = core.ClipSetStart
	ClipSetEnd       = core.ClipSetEnd
	ClipClear        = core.ClipClear
	Unlock           = core.Unlock
	Refresh          = core.Refresh
	QueueUp          = core.QueueUp
	QueueDown        = core.QueueDown
	Source           = core.Source
	LoginImage       = core.LoginImage
	Logout           = core.Logout
	Back             = core.Back
	Sync             = core.Sync
	VideoParts       = core.VideoParts
	EditAlias        = core.EditAlias
	OpenSource       = core.OpenSource
	Discover         = core.Discover
	LibraryView      = core.LibraryView
	ManagePlaylist   = core.ManagePlaylist
	LikeTrack        = core.LikeTrack
	FMTrash          = core.FMTrash
)

func Default() *Keymap                  { return &Keymap{core.Default()} }
func Load(path string) (*Keymap, error) { k, _, e := LoadWithWarnings(path); return k, e }
func LoadWithWarnings(path string) (*Keymap, []string, error) {
	k, w, e := core.LoadWithWarnings(path)
	if e != nil {
		return nil, w, e
	}
	return &Keymap{k}, w, nil
}
func ExampleTOML() string { return core.ExampleTOML() }
func (k *Keymap) Match(a Action, key tea.Key) bool {
	if k == nil {
		return false
	}
	return k.Keymap.Match(a, fromTea(key))
}
func fromTea(k tea.Key) core.Key {
	out := core.Key{Code: k.Code, Text: k.Text}
	switch k.Code {
	case tea.KeySpace:
		out.Code = core.KeySpace
	case tea.KeyEnter:
		out.Code = core.KeyEnter
	case tea.KeyTab:
		out.Code = core.KeyTab
	case tea.KeyEscape:
		out.Code = core.KeyEscape
	case tea.KeyBackspace:
		out.Code = core.KeyBackspace
	case tea.KeyDelete:
		out.Code = core.KeyDelete
	case tea.KeyUp:
		out.Code = core.KeyUp
	case tea.KeyDown:
		out.Code = core.KeyDown
	case tea.KeyLeft:
		out.Code = core.KeyLeft
	case tea.KeyRight:
		out.Code = core.KeyRight
	case tea.KeyPgUp:
		out.Code = core.KeyPgUp
	case tea.KeyPgDown:
		out.Code = core.KeyPgDown
	case tea.KeyHome:
		out.Code = core.KeyHome
	case tea.KeyEnd:
		out.Code = core.KeyEnd
	case tea.KeyF1:
		out.Code = core.KeyF1
	case tea.KeyF2:
		out.Code = core.KeyF2
	case tea.KeyF3:
		out.Code = core.KeyF3
	case tea.KeyF4:
		out.Code = core.KeyF4
	case tea.KeyF5:
		out.Code = core.KeyF5
	case tea.KeyF6:
		out.Code = core.KeyF6
	case tea.KeyF7:
		out.Code = core.KeyF7
	case tea.KeyF8:
		out.Code = core.KeyF8
	case tea.KeyF9:
		out.Code = core.KeyF9
	case tea.KeyF10:
		out.Code = core.KeyF10
	case tea.KeyF11:
		out.Code = core.KeyF11
	case tea.KeyF12:
		out.Code = core.KeyF12
	}
	if k.Mod&tea.ModCtrl != 0 {
		out.Mod |= core.ModCtrl
	}
	if k.Mod&tea.ModAlt != 0 {
		out.Mod |= core.ModAlt
	}
	if k.Mod&tea.ModShift != 0 {
		out.Mod |= core.ModShift
	}
	if k.Mod&tea.ModSuper != 0 {
		out.Mod |= core.ModSuper
	}
	return out
}
func ParseKey(raw string) (tea.Key, error) {
	k, e := core.ParseKey(raw)
	if e != nil {
		return tea.Key{}, e
	}
	out := tea.Key{Code: k.Code, Text: k.Text}
	switch k.Code {
	case core.KeySpace:
		out.Code = tea.KeySpace
	case core.KeyEnter:
		out.Code = tea.KeyEnter
	case core.KeyTab:
		out.Code = tea.KeyTab
	case core.KeyEscape:
		out.Code = tea.KeyEscape
	case core.KeyBackspace:
		out.Code = tea.KeyBackspace
	case core.KeyDelete:
		out.Code = tea.KeyDelete
	case core.KeyUp:
		out.Code = tea.KeyUp
	case core.KeyDown:
		out.Code = tea.KeyDown
	case core.KeyLeft:
		out.Code = tea.KeyLeft
	case core.KeyRight:
		out.Code = tea.KeyRight
	case core.KeyPgUp:
		out.Code = tea.KeyPgUp
	case core.KeyPgDown:
		out.Code = tea.KeyPgDown
	case core.KeyHome:
		out.Code = tea.KeyHome
	case core.KeyEnd:
		out.Code = tea.KeyEnd
	case core.KeyF1:
		out.Code = tea.KeyF1
	case core.KeyF2:
		out.Code = tea.KeyF2
	case core.KeyF3:
		out.Code = tea.KeyF3
	case core.KeyF4:
		out.Code = tea.KeyF4
	case core.KeyF5:
		out.Code = tea.KeyF5
	case core.KeyF6:
		out.Code = tea.KeyF6
	case core.KeyF7:
		out.Code = tea.KeyF7
	case core.KeyF8:
		out.Code = tea.KeyF8
	case core.KeyF9:
		out.Code = tea.KeyF9
	case core.KeyF10:
		out.Code = tea.KeyF10
	case core.KeyF11:
		out.Code = tea.KeyF11
	case core.KeyF12:
		out.Code = tea.KeyF12
	}
	if k.Mod&core.ModCtrl != 0 {
		out.Mod |= tea.ModCtrl
	}
	if k.Mod&core.ModAlt != 0 {
		out.Mod |= tea.ModAlt
	}
	if k.Mod&core.ModShift != 0 {
		out.Mod |= tea.ModShift
	}
	if k.Mod&core.ModSuper != 0 {
		out.Mod |= tea.ModSuper
	}
	return out, nil
}
