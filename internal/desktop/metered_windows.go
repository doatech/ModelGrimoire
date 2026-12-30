package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetNetworkConnectivityHint = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetNetworkConnectivityHint")

// connectivityHint is NL_NETWORK_CONNECTIVITY_HINT.
type connectivityHint struct {
	level, cost                     int32
	approaching, overLimit, roaming uint8
}

// NL_NETWORK_CONNECTIVITY_COST_HINT's metered values.
const (
	costFixed    = 2
	costVariable = 3
)

func metered() bool {
	// Windows 10 2004 and later: before, the network is never taken as
	// metered.
	if procGetNetworkConnectivityHint.Find() != nil {
		return false
	}
	var h connectivityHint
	if r, _, _ := procGetNetworkConnectivityHint.Call(uintptr(unsafe.Pointer(&h))); r != 0 {
		return false
	}
	return h.cost == costFixed || h.cost == costVariable || h.roaming != 0 || h.overLimit != 0
}
