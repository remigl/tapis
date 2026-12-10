//go:build windows

package focus

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32         = syscall.NewLazyDLL("ole32.dll")
	oleaut32      = syscall.NewLazyDLL("oleaut32.dll")
	pCoInit       = ole32.NewProc("CoInitializeEx")
	pCoCreate     = ole32.NewProc("CoCreateInstance")
	pVariantClear = oleaut32.NewProc("VariantClear")
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var (
	clsidCUIAutomation = guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation   = guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
)

// comObj is a COM interface pointer: its first word points to the vtable.
type comObj struct{ vtbl *[64]uintptr }

func (o *comObj) call(method int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObj) release() { o.call(2) }

// VARIANT (24 bytes on 64-bit Windows, 16 on 32-bit).
type variant struct {
	vt       uint16
	reserved [3]uint16
	val      [16]byte
}

const (
	// vtable indexes (UIAutomationClient.h)
	uiaElementFromPoint       = 7 // IUIAutomation
	uiaGetFocusedElement      = 8
	elemGetCurrentPropertyVal = 10 // IUIAutomationElement

	propBoundingRectangle   = 30001
	propControlType         = 30003
	propIsEnabled           = 30010
	propIsKeyboardFocusable = 30009
	propIsPassword          = 30019
	propIsValuePatternAvail = 30043
	propValueIsReadOnly     = 30046
	propLegacyRole          = 30095
	propLegacyState         = 30096

	vtEmpty = 0
	vtI4    = 3
	vtBool  = 11
)

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	pGetCursorPos     = user32.NewProc("GetCursorPos")
	pGetGUIThreadInfo = user32.NewProc("GetGUIThreadInfo")
	pWindowFromPoint  = user32.NewProc("WindowFromPoint")
	pGetAncestor      = user32.NewProc("GetAncestor")
)

type request struct {
	afterClick bool
	reply      chan bool
}

type probe struct{ req chan request }

// All UI Automation calls happen on one OS thread, in the COM
// multithreaded apartment.
func newProbe() Probe {
	p := &probe{req: make(chan request)}
	ready := make(chan bool)
	go func() {
		runtime.LockOSThread()
		pCoInit.Call(0, 0) // COINIT_MULTITHREADED
		var uia *comObj
		if r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, 1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&uia))); r != 0 || uia == nil {
			ready <- false
			return
		}
		ready <- true
		for rq := range p.req {
			rq.reply <- editable(uia, rq.afterClick)
		}
		uia.release()
	}()
	if !<-ready {
		return nil
	}
	return p
}

func property(el *comObj, id int) (uint16, int32) {
	var v variant
	if el.call(elemGetCurrentPropertyVal, uintptr(id), uintptr(unsafe.Pointer(&v))) != 0 {
		return vtEmpty, 0
	}
	defer pVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	switch v.vt {
	case vtI4:
		return vtI4, *(*int32)(unsafe.Pointer(&v.val[0]))
	case vtBool:
		return vtBool, int32(*(*int16)(unsafe.Pointer(&v.val[0])))
	}
	return v.vt, 0
}

func props(el *comObj) Props {
	if el == nil {
		return Props{}
	}
	p := Props{Found: true}
	_, p.ControlType = property(el, propControlType)
	vt, ro := property(el, propValueIsReadOnly)
	p.ReadOnlyVT, p.ReadOnly = vt == vtBool, ro != 0
	_, v := property(el, propIsValuePatternAvail)
	p.HasValue = v != 0
	_, v = property(el, propIsKeyboardFocusable)
	p.Focusable = v != 0
	vt, v = property(el, propIsEnabled)
	p.Enabled = vt != vtBool || v != 0 // unknown counts as enabled
	_, v = property(el, propIsPassword)
	p.Password = v != 0
	_, p.LegacyRole = property(el, propLegacyRole)
	_, p.LegacyState = property(el, propLegacyState)
	return p
}

// guiThreadInfo is GUITHREADINFO.
type guiThreadInfo struct {
	size                                               uint32
	flags                                              uint32
	active, focus, capture, menuOwner, moveSize, caret uintptr
	caretRect                                          [4]int32
}

type point struct{ x, y int32 }

// caretWindow returns the window showing a text caret in the foreground
// application (classic text fields, consoles), or 0.
func caretWindow() uintptr {
	var gti guiThreadInfo
	gti.size = uint32(unsafe.Sizeof(gti))
	if r, _, _ := pGetGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&gti))); r == 0 {
		return 0
	}
	w, h := gti.caretRect[2]-gti.caretRect[0], gti.caretRect[3]-gti.caretRect[1]
	if gti.caret == 0 || h <= 0 || w >= 40 { // a real caret is a thin bar
		return 0
	}
	return gti.caret
}

func windowAt(pt point) uintptr {
	var h uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		h, _, _ = pWindowFromPoint.Call(uintptr(uint32(pt.x)) | uintptr(uint32(pt.y))<<32)
	} else {
		h, _, _ = pWindowFromPoint.Call(uintptr(pt.x), uintptr(pt.y))
	}
	return h
}

// safeArray is a one-dimensional SAFEARRAY.
type safeArray struct {
	dims, features  uint16
	elemSize, locks uint32
	data            unsafe.Pointer
	count           uint32
	lowerBound      int32
}

// contains reports whether the element's screen rectangle contains pt.
// The rectangle is a VT_ARRAY|VT_R8 SAFEARRAY: left, top, width, height.
func contains(el *comObj, pt point) bool {
	var v variant
	if el.call(elemGetCurrentPropertyVal, propBoundingRectangle, uintptr(unsafe.Pointer(&v))) != 0 {
		return false
	}
	defer pVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.vt != 0x2005 { // VT_ARRAY | VT_R8
		return false
	}
	sa := *(**safeArray)(unsafe.Pointer(&v.val[0]))
	if sa == nil || sa.dims != 1 || sa.elemSize != 8 || sa.count < 4 || sa.data == nil {
		return false
	}
	r := unsafe.Slice((*float64)(sa.data), 4)
	x, y := float64(pt.x), float64(pt.y)
	return r[2] > 0 && r[3] > 0 && x >= r[0] && x < r[0]+r[2] && y >= r[1] && y < r[1]+r[3]
}

// editable answers "is the computer waiting for text here?".
//
// After a click (afterClick), only the clicked place counts: the element
// under the pointer, or the focused text field if the click landed inside
// it, or a text caret in the clicked window. A text field that merely
// keeps the focus while something else is clicked (a chat box while you
// click a message, a document while you click the toolbar) does not count.
//
// Without a click (periodic check), the focused element and the caret are
// used: this only serves to put the keyboard away when typing is over.
func editable(uia *comObj, afterClick bool) bool {
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if afterClick {
		var hit *comObj
		var r uintptr
		if unsafe.Sizeof(uintptr(0)) == 8 { // POINT passed by value in one register
			r = uia.call(uiaElementFromPoint, uintptr(uint32(pt.x))|uintptr(uint32(pt.y))<<32, uintptr(unsafe.Pointer(&hit)))
		} else {
			r = uia.call(uiaElementFromPoint, uintptr(pt.x), uintptr(pt.y), uintptr(unsafe.Pointer(&hit)))
		}
		if r == 0 && hit != nil {
			ok := Accepts(props(hit))
			hit.release()
			if ok {
				return true
			}
		}
	}
	var el *comObj
	if uia.call(uiaGetFocusedElement, uintptr(unsafe.Pointer(&el))) == 0 && el != nil {
		ok := Accepts(props(el)) && (!afterClick || contains(el, pt))
		el.release()
		if ok {
			return true
		}
	}
	cw := caretWindow()
	if cw == 0 {
		return false
	}
	if !afterClick {
		return true
	}
	// The click landed in the very window that shows the caret (a console,
	// a classic text box): its parent windows do not count.
	return windowAt(pt) == cw
}

// Editable asks the UI Automation thread; it gives up after 300 ms (an
// application that does not answer counts as "not a text field").
func (p *probe) Editable(afterClick bool) bool {
	rq := request{afterClick: afterClick, reply: make(chan bool, 1)}
	select {
	case p.req <- rq:
	case <-time.After(300 * time.Millisecond):
		return false
	}
	select {
	case v := <-rq.reply:
		return v
	case <-time.After(300 * time.Millisecond):
		return false
	}
}

// Close is a no-op: the probe lives as long as Tapis.
func (p *probe) Close() {}
