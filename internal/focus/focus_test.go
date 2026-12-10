package focus

import "testing"

func TestAccepts(t *testing.T) {
	on := func(p Props) Props { p.Found, p.Enabled = true, true; return p }
	cases := []struct {
		name string
		p    Props
		want bool
	}{
		{"nothing focused", Props{}, false},
		{"text box", on(Props{ControlType: CtEdit}), true},
		{"read-only text box", on(Props{ControlType: CtEdit, ReadOnlyVT: true, ReadOnly: true}), false},
		{"disabled text box", Props{Found: true, ControlType: CtEdit}, false},
		{"password field", on(Props{ControlType: CtEdit, Password: true}), true},
		{"web chat box (contenteditable)", on(Props{ControlType: CtGroupLike, LegacyRole: roleText, Focusable: true}), true},
		{"Word / Notepad document", on(Props{ControlType: CtDocument, LegacyRole: roleText, Focusable: true}), true},
		{"text inside a page (not focusable)", on(Props{ControlType: CtGroupLike, LegacyRole: roleText}), false},
		{"link with a value", on(Props{ControlType: ctHyperlink, HasValue: true, Focusable: true, ReadOnlyVT: true}), false},
		{"label", on(Props{ControlType: ctText, LegacyRole: roleText, Focusable: true}), false},
		{"tab", on(Props{ControlType: ctTabItem, Focusable: true}), false},
		{"web page (read-only document)", on(Props{ControlType: CtDocument, LegacyRole: 15, LegacyState: stateReadOnly}), false},
		{"read-only text (MSAA)", on(Props{ControlType: CtEdit, LegacyRole: roleText, LegacyState: stateReadOnly}), false},
		{"button", on(Props{ControlType: CtButton, Focusable: true}), false},
		{"list item", on(Props{ControlType: CtListItem, HasValue: true, ReadOnlyVT: true}), false},
		{"editable custom widget", on(Props{ControlType: 50025, HasValue: true, Focusable: true, ReadOnlyVT: true}), true},
		{"custom widget, value unknown", on(Props{ControlType: 50025, HasValue: true, Focusable: true}), false},
	}
	for _, c := range cases {
		if got := Accepts(c.p); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

const CtGroupLike = 50026
