// Package focus tells whether the computer is waiting for text: a text
// box, a search field, a document, a terminal… so that the phone can open
// its keyboard automatically.
//
//   - Windows: UI Automation (the accessibility API also used by screen
//     readers and the Windows touch keyboard), plus the system text caret.
//   - Other systems: not supported yet (the phone keyboard opens manually).
package focus

// Probe reports whether the computer expects text input.
type Probe interface {
	// Editable checks the focused element and the system caret. When
	// afterClick is true, the element under the mouse pointer is also
	// checked (the place that was just clicked).
	Editable(afterClick bool) bool
	Close()
}

// New returns a probe, or nil if the system is not supported.
func New() Probe { return newProbe() }

// Props are the accessibility properties used to decide.
type Props struct {
	Found       bool
	ControlType int32
	ReadOnlyVT  bool // the value's read-only flag is known
	ReadOnly    bool
	HasValue    bool // supports the Value pattern
	Focusable   bool
	Enabled     bool
	Password    bool
	LegacyRole  int32 // MSAA role
	LegacyState int32 // MSAA state
}

// UI Automation control types and MSAA constants.
const (
	CtButton   = 50000
	CtCheckBox = 50002
	CtComboBox = 50003
	CtEdit     = 50004
	CtListItem = 50007
	CtMenuItem = 50011
	CtTreeItem = 50024
	CtDataItem = 50029
	CtDocument = 50030

	ctHyperlink   = 50005
	ctImage       = 50006
	ctMenu        = 50009
	ctMenuBar     = 50010
	ctProgressBar = 50012
	ctRadioButton = 50013
	ctScrollBar   = 50014
	ctSlider      = 50015
	ctSpinner     = 50016
	ctTab         = 50018
	ctTabItem     = 50019
	ctText        = 50020 // static text (labels)
	ctToolBar     = 50021
	ctToolTip     = 50022
	ctSplitButton = 50031
	ctHeader      = 50034
	ctHeaderItem  = 50035
	ctTitleBar    = 50037

	roleText       = 42   // ROLE_SYSTEM_TEXT: editable text
	stateReadOnly  = 0x40 // STATE_SYSTEM_READONLY
	stateUnavail   = 0x1  // STATE_SYSTEM_UNAVAILABLE
	stateProtected = 0x20000000
)

// Accepts decides from accessibility properties whether an element accepts
// typing. Kept separate from the Windows calls so it can be tested.
func Accepts(p Props) bool {
	if !p.Found || !p.Enabled {
		return false
	}
	if p.ReadOnlyVT && p.ReadOnly {
		return false
	}
	if p.LegacyState&stateReadOnly != 0 || p.LegacyState&stateUnavail != 0 {
		return false
	}
	switch p.ControlType {
	case CtEdit:
		return true // text boxes, search fields, address bars
	case CtButton, CtCheckBox, CtListItem, CtMenuItem, CtTreeItem, CtDataItem,
		ctHyperlink, ctImage, ctMenu, ctMenuBar, ctProgressBar, ctRadioButton, ctScrollBar,
		ctSlider, ctSpinner, ctTab, ctTabItem, ctText, ctToolBar, ctToolTip, ctSplitButton,
		ctHeader, ctHeaderItem, ctTitleBar:
		return false // never a place to type, whatever else it reports
	}
	if p.Password || p.LegacyState&stateProtected != 0 {
		return true
	}
	// Editable text as browsers and rich editors report it (contenteditable
	// areas, chat boxes, Word and Notepad documents, editable combo boxes).
	if p.LegacyRole == roleText && p.Focusable {
		return true
	}
	// Other widgets: only with an explicitly writable value.
	return p.HasValue && p.Focusable && p.ReadOnlyVT && !p.ReadOnly
}
