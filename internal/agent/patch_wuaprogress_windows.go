//go:build windows

package agent

// Progress of Windows Update downloads and installs. The synchronous WUA
// calls give no progress, so the agent starts the asynchronous ones
// (BeginDownload, BeginInstall) and polls the job's GetProgress. WUA wants
// callback objects for those calls; for scripting clients any automation
// object with a DISPID 0 will do, so the agent hands it a minimal IDispatch
// that accepts every call and does nothing. When the asynchronous call fails
// the agent falls back to the synchronous one.

import (
	"context"
	"sync"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

const (
	hrOK          = 0
	hrNoInterface = 0x80004002
	hrNotImpl     = 0x80004001
	hrUnknownName = 0x80020006
)

var (
	nopDispatchOnce sync.Once
	nopDispatchPtr  uintptr
)

var (
	iidIUnknown  = ole.IID_IUnknown
	iidIDispatch = ole.IID_IDispatch
)

// nopDispatch returns a static COM object (IUnknown and IDispatch) whose
// methods all succeed and do nothing. It lives outside the Go heap and is
// never freed.
func nopDispatch() *ole.IDispatch {
	nopDispatchOnce.Do(func() {
		vtbl := []uintptr{
			syscall.NewCallback(func(this uintptr, riid *ole.GUID, ppv *uintptr) uintptr { // QueryInterface
				if riid != nil && (ole.IsEqualGUID(riid, iidIUnknown) || ole.IsEqualGUID(riid, iidIDispatch)) {
					*ppv = this
					return hrOK
				}
				*ppv = 0
				return hrNoInterface
			}),
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // AddRef
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
			syscall.NewCallback(func(this uintptr, n *uint32) uintptr { // GetTypeInfoCount
				if n != nil {
					*n = 0
				}
				return hrOK
			}),
			syscall.NewCallback(func(this, i, lcid, pp uintptr) uintptr { return hrNotImpl }),                   // GetTypeInfo
			syscall.NewCallback(func(this, riid, names, n, lcid, ids uintptr) uintptr { return hrUnknownName }), // GetIDsOfNames
			syscall.NewCallback(func(this, id, riid, lcid, flags, params, result, excep, argErr uintptr) uintptr { // Invoke
				return hrOK
			}),
		}
		size := uintptr(len(vtbl)+1) * unsafe.Sizeof(uintptr(0))
		mem, err := windows.LocalAlloc(windows.LMEM_FIXED|windows.LMEM_ZEROINIT, uint32(size))
		if err != nil || mem == 0 {
			return
		}
		words := unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(nil), mem)), len(vtbl)+1)
		// Word 0 is the object (its vtable pointer); the table follows.
		words[0] = mem + unsafe.Sizeof(uintptr(0))
		copy(words[1:], vtbl)
		nopDispatchPtr = mem
	})
	if nopDispatchPtr == 0 {
		return nil
	}
	return *(**ole.IDispatch)(unsafe.Pointer(&nopDispatchPtr))
}

// wuaRun calls method (Download or Install) on obj. With poll it runs the
// asynchronous variant and passes the job's progress (IDownloadProgress or
// IInstallationProgress) to poll about once a second.
func wuaRun(ctx context.Context, obj *ole.IDispatch, method string, async bool, poll func(p *ole.IDispatch)) (*ole.IDispatch, error) {
	if !async {
		return dispCall(obj, method)
	}
	cb := nopDispatch()
	if cb == nil {
		return dispCall(obj, method)
	}
	job, err := dispCall(obj, "Begin"+method, cb, cb, "")
	if err != nil {
		return dispCall(obj, method) // the synchronous call still works
	}
	defer job.Release()
	aborted := false
	for !boolProp(job, "IsCompleted") {
		if ctx.Err() != nil && !aborted {
			aborted = true
			_, _ = oleutil.CallMethod(job, "RequestAbort")
		}
		if p, err := dispCall(job, "GetProgress"); err == nil {
			poll(p)
			p.Release()
		}
		time.Sleep(time.Second)
	}
	if p, err := dispCall(job, "GetProgress"); err == nil {
		poll(p)
		p.Release()
	}
	return dispCall(obj, "End"+method, job)
}
