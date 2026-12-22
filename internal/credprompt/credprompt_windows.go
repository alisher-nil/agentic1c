//go:build windows

package credprompt

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	credui            = windows.NewLazySystemDLL("credui.dll")
	procPrompt        = credui.NewProc("CredUIPromptForWindowsCredentialsW")
	procPack          = credui.NewProc("CredPackAuthenticationBufferW")
	procUnpack        = credui.NewProc("CredUnPackAuthenticationBufferW")
	ole32             = windows.NewLazySystemDLL("ole32.dll")
	procCoTaskMemFree = ole32.NewProc("CoTaskMemFree")
	user32            = windows.NewLazySystemDLL("user32.dll")
	procForeground    = user32.NewProc("GetForegroundWindow")
)

const (
	creduiwinGeneric           = 0x1
	credPackGenericCredentials = 0x4
	errorCancelled             = 1223
)

type credUIInfo struct {
	cbSize         uint32
	hwndParent     uintptr
	pszMessageText *uint16
	pszCaptionText *uint16
	hbmBanner      uintptr
}

// Supported сообщает, есть ли системное окно на этой ОС.
func Supported() bool { return credui.Load() == nil }

// Prompt показывает окно Windows для ввода учётных данных. user подставляется в поле имени.
// Окно сразу забирает ввод с клавиатуры, и нажатия, сделанные в другом окне, могут его закрыть.
// Поэтому если окно закрылось быстрее двух секунд, оно показывается ещё раз.
func Prompt(caption, message, user string) (Credentials, error) {
	start := time.Now()
	cred, err := prompt(caption, message, user)
	if errors.Is(err, ErrCancelled) && time.Since(start) < 2*time.Second {
		return prompt(caption, message, user)
	}
	return cred, err
}

func prompt(caption, message, user string) (Credentials, error) {
	if err := credui.Load(); err != nil {
		return Credentials{}, fmt.Errorf("системное окно недоступно: %w", err)
	}
	captionPtr, _ := windows.UTF16PtrFromString(caption)
	messagePtr, _ := windows.UTF16PtrFromString(message)
	parent, _, _ := procForeground.Call()
	info := credUIInfo{hwndParent: parent, pszMessageText: messagePtr, pszCaptionText: captionPtr}
	info.cbSize = uint32(unsafe.Sizeof(info))

	in, err := pack(user)
	if err != nil {
		return Credentials{}, err
	}
	var inPtr uintptr
	if len(in) > 0 {
		inPtr = uintptr(unsafe.Pointer(&in[0]))
	}

	var authPackage uint32
	var out unsafe.Pointer
	var outSize uint32
	var save int32
	r, _, _ := procPrompt.Call(
		uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&authPackage)),
		inPtr, uintptr(len(in)),
		uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&outSize)),
		uintptr(unsafe.Pointer(&save)), creduiwinGeneric)
	runtime.KeepAlive(in) // inPtr — число: без этого сборщик мог бы освободить буфер, пока окно открыто
	if r == errorCancelled {
		return Credentials{}, ErrCancelled
	}
	if r != 0 {
		return Credentials{}, fmt.Errorf("окно ввода учётных данных: %w", windows.Errno(r))
	}
	defer func() {
		clear(unsafe.Slice((*byte)(out), outSize))
		procCoTaskMemFree.Call(uintptr(out))
	}()
	return unpack(out, outSize)
}

func pack(user string) ([]byte, error) {
	if user == "" {
		return nil, nil
	}
	userPtr, _ := windows.UTF16PtrFromString(user)
	emptyPtr, _ := windows.UTF16PtrFromString("")
	var size uint32
	procPack.Call(credPackGenericCredentials, uintptr(unsafe.Pointer(userPtr)), uintptr(unsafe.Pointer(emptyPtr)), 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	r, _, err := procPack.Call(credPackGenericCredentials, uintptr(unsafe.Pointer(userPtr)), uintptr(unsafe.Pointer(emptyPtr)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return nil, fmt.Errorf("подготовка окна: %w", err)
	}
	return buf[:size], nil
}

func unpack(buf unsafe.Pointer, size uint32) (Credentials, error) {
	const max = 1024
	user := make([]uint16, max)
	domain := make([]uint16, max)
	password := make([]uint16, max)
	userLen, domainLen, passwordLen := uint32(max), uint32(max), uint32(max)
	defer clear(password)
	r, _, err := procUnpack.Call(0, uintptr(buf), uintptr(size),
		uintptr(unsafe.Pointer(&user[0])), uintptr(unsafe.Pointer(&userLen)),
		uintptr(unsafe.Pointer(&domain[0])), uintptr(unsafe.Pointer(&domainLen)),
		uintptr(unsafe.Pointer(&password[0])), uintptr(unsafe.Pointer(&passwordLen)))
	if r == 0 {
		return Credentials{}, fmt.Errorf("разбор введённых данных: %w", err)
	}
	return Credentials{User: windows.UTF16ToString(user), Password: windows.UTF16ToString(password)}, nil
}
