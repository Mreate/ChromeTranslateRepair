package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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
	procGetUnicastIPAddressEntry        = iphlpapi.NewProc("GetUnicastIpAddressEntry")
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

type interfaceView struct {
	index int
	flags net.Flags
	addrs []net.Addr
}

type aliasState struct {
	found    bool
	index    int
	loopback bool
	created  int64
}

func findAliasState(views []interfaceView) aliasState {
	for _, iface := range views {
		for _, addr := range iface.addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip != nil && ip.String() == localAliasIP {
				return aliasState{found: true, index: iface.index, loopback: iface.flags&net.FlagLoopback != 0}
			}
		}
	}
	return aliasState{}
}

func currentAliasState() (aliasState, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return aliasState{}, err
	}
	views := make([]interfaceView, 0, len(interfaces))
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return aliasState{}, fmt.Errorf("读取接口 %d 地址失败：%w", iface.Index, err)
		}
		views = append(views, interfaceView{index: iface.Index, flags: iface.Flags, addrs: addrs})
	}
	state := findAliasState(views)
	if state.found {
		created, err := aliasCreationTime(state.index)
		if err != nil {
			return aliasState{}, err
		}
		state.created = created
	}
	return state, nil
}

func aliasCreationTime(index int) (int64, error) {
	if err := ensureAliasProc(procGetUnicastIPAddressEntry, "GetUnicastIpAddressEntry"); err != nil {
		return 0, err
	}
	var buffer unicastRowBuffer
	row := buffer.row()
	if err := initializeUnicastRow(row); err != nil {
		return 0, err
	}
	row.Address = ipv4Sockaddr(net.ParseIP(localAliasIP))
	row.InterfaceIndex = uint32(index)
	status, _, _ := procGetUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(row)))
	runtime.KeepAlive(row)
	if uint32(status) != netioSuccess {
		return 0, &ipHelperError{op: "读取回环别名身份", code: syscall.Errno(status)}
	}
	return row.CreationTimeStamp, nil
}

func aliasPresent() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	views := make([]interfaceView, 0, len(interfaces))
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		views = append(views, interfaceView{index: iface.Index, flags: iface.Flags, addrs: addrs})
	}
	return findAliasState(views).found
}

func ownedAliasOnLoopback() bool {
	state, err := currentAliasState()
	if err != nil || !state.found || !state.loopback {
		return false
	}
	lease, owned, err := loadAliasLease()
	return err == nil && owned && localAliasLeaseMatches(state, lease)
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
	if status == netioSuccess {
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
	return filepath.Join(systemWindowsDirectory(), "System32", "netsh.exe")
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
		return fmt.Errorf("netsh %s 地址：%w\n%s", action, err, windowsOutputDetail(output))
	}
	return nil
}

// ensureLocalAlias adds the public-space address to the loopback interface.
// It returns added=true only when this call created the address.
func ensureLocalAlias() (bool, error) {
	state, err := currentAliasState()
	if err != nil {
		return false, err
	}
	if state.found {
		if !state.loopback {
			return false, fmt.Errorf("地址 %s 已存在于非回环接口 %d，拒绝接管", localAliasIP, state.index)
		}
		lease, owned, err := loadAliasLease()
		if err != nil {
			return false, err
		}
		if owned && localAliasLeaseMatches(state, lease) {
			return false, nil
		}
		return false, fmt.Errorf("地址 %s 已存在于回环接口 %d，但没有本应用租约，拒绝接管", localAliasIP, state.index)
	}
	index, err := loopbackInterfaceIndex()
	if err != nil {
		return false, err
	}
	if apiErr := createAlias(index); apiErr != nil {
		var helperErr *ipHelperError
		if errors.As(apiErr, &helperErr) && helperErr.code == netioObjectAlreadyExists {
			return false, fmt.Errorf("地址 %s 被并发创建，拒绝接管：%w", localAliasIP, apiErr)
		}
		log.Printf("IP Helper 添加回环别名失败，改用 netsh：%v", apiErr)
		if netshErr := runNetshAlias("add", index, true, true); netshErr != nil {
			return false, fmt.Errorf("%v；%v", apiErr, netshErr)
		}
	}
	for i := 0; i < 40; i++ {
		created, queryErr := aliasCreationTime(index)
		if queryErr == nil && created != 0 {
			if err := saveAliasLease(localAliasLease{Address: localAliasIP, InterfaceIndex: index, Created: created}); err != nil {
				_ = deleteAlias(index)
				return false, fmt.Errorf("记录回环别名租约失败：%w", err)
			}
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = deleteAlias(index)
	return false, fmt.Errorf("别名 %s 已添加但无法验证精确身份", localAliasIP)
}

// removeLocalAlias deletes only an alias whose administrator-only lease matches
// the current loopback interface. Preexisting or foreign addresses are preserved.
func removeLocalAlias() error {
	state, err := currentAliasState()
	if err != nil {
		return err
	}
	lease, owned, err := loadAliasLease()
	if err != nil {
		return err
	}
	if !owned {
		if state.found {
			log.Printf("保留没有本应用租约的地址 %s", localAliasIP)
		}
		return nil
	}
	if !state.found {
		return clearAliasLease()
	}
	if !localAliasLeaseMatches(state, lease) {
		log.Printf("回环别名租约与当前接口不匹配，保留地址 %s 并清除过期租约", localAliasIP)
		return clearAliasLease()
	}

	index := state.index
	var errs []error
	if err := deleteAlias(index); err != nil {
		errs = append(errs, err)
	}
	for i := 0; i < 20 && aliasPresent(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if aliasPresent() {
		log.Printf("IP Helper 未能移除别名 %s，改用 netsh 重试", localAliasIP)
		if err := runNetshAlias("delete", index, false, true); err != nil {
			if err2 := runNetshAlias("delete", index, false, false); err2 != nil {
				errs = append(errs, err, err2)
			}
		}
		for i := 0; i < 20 && aliasPresent(); i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if aliasPresent() {
		errs = append(errs, fmt.Errorf("别名 %s 仍然存在", localAliasIP))
		return errors.Join(errs...)
	}
	if err := clearAliasLease(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
