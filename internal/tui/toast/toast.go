package toast

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/render"
	"github.com/gechr/x/ansi"
)

const (
	Prefix        = "status-toast/"
	MaxShown      = 5
	BorderPeriod  = time.Second
	SlideDuration = 150 * time.Millisecond
)

var LineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", constant.Newline, " ")

type Toast struct {
	ID       ID         `json:"-"`
	Text     string     `json:"-"`
	IsErr    bool       `json:"-"`
	Pending  bool       `json:"-"`
	Entrance anim.Value `json:"-"`
}

func (t Toast) LayerID() bloom.ID {
	return bloom.ID(fmt.Sprintf("%s%d", Prefix, t.ID))
}

type ID uint64

type ExpiredMsg ID

// Stack holds the visible toasts, newest first. It keeps the entries by value
// so Bubble Tea model copies are independent.
type Stack struct {
	Entries [MaxShown]Toast `json:"-"` // newest first
	Count   int             `json:"-"`
	nextID  ID
}

func (s *Stack) Latest() Toast { return s.Entries[0] }

func (s *Stack) Push(text string, isErr, pending bool) ID {
	s.nextID++
	s.insert(Toast{ID: s.nextID, Text: text, IsErr: isErr, Pending: pending})
	return s.nextID
}

func (s *Stack) Finish(id ID, text string, isErr bool) ID {
	if id == 0 {
		return s.Push(text, isErr, false)
	}
	result := Toast{ID: id, Text: text, IsErr: isErr}
	for i, toast := range s.Entries[:s.Count] {
		if toast.ID == id {
			result.Entrance = toast.Entrance
			s.Entries[i] = result
			return id
		}
	}
	// A long-running operation may have scrolled out of the stack.
	s.insert(result)
	return id
}

func (s *Stack) Failed(id ID) bool {
	for _, toast := range s.Entries[:s.Count] {
		if toast.ID == id {
			return toast.IsErr
		}
	}
	return false
}

func (s *Stack) HasError() bool {
	return slices.ContainsFunc(
		s.Entries[:s.Count],
		func(toast Toast) bool { return toast.IsErr },
	)
}

func (s *Stack) Remove(id ID) {
	for i, toast := range s.Entries[:s.Count] {
		if toast.ID == id {
			s.Count = len(slices.Delete(s.Entries[:s.Count], i, i+1))
			return
		}
	}
}

func (s *Stack) insert(toast Toast) {
	s.Count = min(s.Count+1, len(s.Entries))
	copy(s.Entries[1:s.Count], s.Entries[:s.Count-1])
	s.Entries[0] = toast
}

func Subject(subject, url string) string {
	text := render.StyleRef.Render(subject)
	if url != "" {
		text = ansi.Force().Hyperlink(url, text)
	}
	return text
}
