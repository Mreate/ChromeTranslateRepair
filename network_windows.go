package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// localAliasIP is in the IANA benchmarking range (198.18.0.0/15). Chrome treats
// it as a public address, so a public website may reach it without triggering
// the Local Network Access permission. It is assigned to the loopback
// interface so the traffic stays on this machine.
const localAliasIP = "198.18.0.233"

const (
	aliasPrefixLength = 32

	// NETIO_STATUS values. The IP Helper functions return these directly
	// instead of setting the thread's last error.
	netioSuccess             = 0
	netioNotFound            = 1168
	netioObjectAlreadyExists = 5010

	afInet               = 2
	ipPrefixOriginManual = 1
	ipSuffixOriginManual = 1
	ipDadStatePreferred  = 4
	infiniteLifetime     = 0xFFFFFFFF
)

var (
	iphlpapi = syscall.NewLazyDLL("iphlpapi.dll")

	procInitializeUnicastIPAddressEntry = iphlpapi.NewProc("InitializeUnicastIpAddressEntry")
	procCreateUnicastIPAddressEntry     = iphlpapi.NewProc("CreateUnicastIpAddressEntry")
	procDeleteUnicastIPAddressEntry     = iphlpapi.NewProc("DeleteUnicastIpAddressEntry")
)

// mibUnicastIPAddressRow mirrors MIB_UNICASTIPADDRESS_ROW. The layout follows
// the 64-bit Win32 ABI: SOCKADDR_INET is 28 bytes, NET_LUID forces 8-byte
// alignment, and CreationTimeStamp is a LARGE_INTEGER.
type mibUnicastIPAddressRow struct {
	Address            [28]byte
	InterfaceLuid      uint64
	InterfaceIndex     uint32
	PrefixOrigin       uint32
	SuffixOrigin       uint32
	ValidLifetime      uint32
	PreferredLifetime  uint32
	OnLinkPrefixLength uint8
	SkipAsSource       uint8
	_                  [2]byte
	DadState           uint32
	ScopeID            uint32
	CreationTimeStamp  int64
}

// unicastRowBuffer keeps the row 8-byte aligned and gives the system API room
// beyond the fields we know about. If a newer Windows SDK appends fields to
// MIB_UNICASTIPADDRESS_ROW, InitializeUnicastIpAddressEntry still cannot write
// past this buffer.
type unicastRowBuffer struct {
	align uint64
	data  [128]byte
}

func (b *unicastRowBuffer) row() *mibUnicastIPAddressRow {
	return (*mibUnicastIPAddressRow)(unsafe.Pointer(&b.data[0]))
}

type ipHelperError struct {
	op   string
	code syscall.Errno
}

func (e *ipHelperError) Error() string {
	return fmt.Sprintf("%s 失败：%v（0x%X）", e.op, e.code, uint32(e.code))
}

func ipv4Sockaddr(ip net.IP) [28]byte {
	var addr [28]byte
	v4 := ip.To4()
	if v4 == nil {
		return addr
	}
	binary.LittleEndian.PutUint16(addr[0:2], afInet)
	copy(addr[4:8], v4)
	return addr
}

func ensureAliasProc(proc *syscall.LazyProc, name string) error {
	if err := proc.Find(); err != nil {
		return fmt.Errorf("当前系统不支持 %s：%w", name, err)
	}
	return nil
}

func initializeUnicastRow(row *mibUnicastIPAddressRow) error {
	if err := ensureAliasProc(procInitializeUnicastIPAddressEntry, "InitializeUnicastIpAddressEntry"); err != nil {
		return err
	}
	// InitializeUnicastIpAddressEntry is declared void; it only fills the
	// structure with defaults. There is no status value to check.
	procInitializeUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(row)))
	return nil
}

func aliasPresent() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip != nil && ip.String() == localAliasIP {
				return true
			}
		}
	}
	return false
}

// aliasInterfaceIndex returns the index of the interface that currently owns
// localAliasIP. This handles an alias left on a non-loopback interface by an
// older build or a previous crash.
func aliasInterfaceIndex() (int, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return 0, err
	}
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip != nil && ip.String() == localAliasIP {
				return iface.Index, nil
			}
		}
	}
	return 0, fmt.Errorf("接口上找不到别名 %s", localAliasIP)
}

func loopbackInterfaceIndex() (int, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return 0, err
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip != nil && ip.IsLoopback() && ip.To4() != nil {
				return iface.Index, nil
			}
		}
	}
	return 0, fmt.Errorf("找不到 IPv4 回环接口")
}

func createAlias(index int) error {
	if err := ensureAliasProc(procCreateUnicastIPAddressEntry, "CreateUnicastIpAddressEntry"); err != nil {
		return err
	}
	ip := net.ParseIP(localAliasIP).To4()
	if ip == nil {
		return fmt.Errorf("无效的回环别名地址：%s", localAliasIP)
	}

	var buffer unicastRowBuffer
	row := buffer.row()
	if err := initializeUnicastRow(row); err != nil {
		return err
	}
	row.Address = ipv4Sockaddr(ip)
	row.InterfaceLuid = 0
	row.InterfaceIndex = uint32(index)
	row.PrefixOrigin = ipPrefixOriginManual
	row.SuffixOrigin = ipSuffixOriginManual
	row.ValidLifetime = infiniteLifetime
	row.PreferredLifetime = infiniteLifetime
	row.OnLinkPrefixLength = aliasPrefixLength
	row.SkipAsSource = 0
	row.DadState = ipDadStatePreferred

	ret, _, _ := procCreateUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(row)))
	runtime.KeepAlive(row)
	status := uint32(ret)
	if status == netioSuccess || status == netioObjectAlreadyExists {
		return nil
	}
	return &ipHelperError{op: "添加回环别名", code: syscall.Errno(status)}
}

func deleteAlias(index int) error {
	if err := ensureAliasProc(procDeleteUnicastIPAddressEntry, "DeleteUnicastIpAddressEntry"); err != nil {
		return err
	}
	ip := net.ParseIP(localAliasIP).To4()
	if ip == nil {
		return fmt.Errorf("无效的回环别名地址：%s", localAliasIP)
	}

	var buffer unicastRowBuffer
	row := buffer.row()
	row.Address = ipv4Sockaddr(ip)
	row.InterfaceIndex = uint32(index)

	ret, _, _ := procDeleteUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(row)))
	runtime.KeepAlive(row)
	status := uint32(ret)
	if status == netioSuccess || status == netioNotFound {
		return nil
	}
	return &ipHelperError{op: "删除回环别名", code: syscall.Errno(status)}
}

func netshPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "netsh.exe")
}

// runNetshAlias is only a fallback for systems where the IP Helper call fails.
// It is hidden and time-limited so a stuck netsh can never leave a console
// window or block shutdown/cleanup forever.
func runNetshAlias(action string, index int, withMask, storeActive bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	args := []string{"interface", "ipv4", action, "address", strconv.Itoa(index), localAliasIP}
	if withMask {
		args = append(args, "255.255.255.255")
	}
	if storeActive {
		args = append(args, "store=active")
	}
	command := exec.CommandContext(ctx, netshPath(), args...)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	output, err := command.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("netsh %s 地址超时", action)
	}
	if err != nil {
		return fmt.Errorf("netsh %s 地址：%w\n%s", action, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// ensureLocalAlias adds the public-space address to the loopback interface.
// It returns added=true only when this call created the address.
func ensureLocalAlias() (bool, error) {
	if aliasPresent() {
		return false, nil
	}
	index, err := loopbackInterfaceIndex()
	if err != nil {
		return false, err
	}
	if apiErr := createAlias(index); apiErr != nil {
		log.Printf("IP Helper 添加回环别名失败，改用 netsh：%v", apiErr)
		if netshErr := runNetshAlias("add", index, true, true); netshErr != nil {
			return false, fmt.Errorf("%v；%v", apiErr, netshErr)
		}
	}
	for i := 0; i < 40; i++ {
		if aliasPresent() {
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Some systems apply the address but do not immediately expose it through
	// GetAdaptersAddresses. Keep going so the caller can fall back to
	// 127.0.233.233; removeLocalAlias still knows how to delete it.
	return true, fmt.Errorf("别名 %s 已添加但未出现在接口地址中", localAliasIP)
}

// removeLocalAlias removes the address even if it was left by a previous crash
// or by netsh rather than the IP Helper API. 198.18.0.233 is a dedicated
// address for this program.
func removeLocalAlias() error {
	var errs []error
	index, indexErr := aliasInterfaceIndex()
	if indexErr != nil {
		if loopback, err := loopbackInterfaceIndex(); err == nil {
			index = loopback
		} else {
			errs = append(errs, err)
		}
	}

	if index != 0 {
		if err := deleteAlias(index); err != nil {
			errs = append(errs, err)
		}
		for i := 0; i < 20 && aliasPresent(); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if aliasPresent() {
			log.Printf("IP Helper 未能移除别名 %s，改用 netsh 重试", localAliasIP)
			if err := runNetshAlias("delete", index, false, true); err != nil {
				// Older netsh builds reject store=active on delete.
				if err2 := runNetshAlias("delete", index, false, false); err2 != nil {
					errs = append(errs, err, err2)
				}
			}
			for i := 0; i < 20 && aliasPresent(); i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
	}

	if aliasPresent() {
		errs = append(errs, fmt.Errorf("别名 %s 仍然存在", localAliasIP))
		return errors.Join(errs...)
	}
	// If the address is gone, errors from deleting an already-absent entry are
	// irrelevant. This keeps cleanup idempotent.
	return nil
}
