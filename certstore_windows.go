package main

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	certStoreProvSystemW = 10
	certSystemStoreLocal = 0x00020000 // CERT_SYSTEM_STORE_LOCAL_MACHINE
	certStoreReadOnly    = 0x00008000 // CERT_STORE_READONLY_FLAG
	x509ASNEncoding      = 0x00000001
	pkcs7ASNEncoding     = 0x00010000
	certStoreAddReplace  = 3 // CERT_STORE_ADD_REPLACE_EXISTING

	certNameSimpleDisplay = 4 // CERT_NAME_SIMPLE_DISPLAY_TYPE
	certSHA1HashPropID    = 3 // CERT_SHA1_HASH_PROP_ID
)

var (
	crypt32 = syscall.NewLazyDLL("crypt32.dll")

	procCertOpenStore                     = crypt32.NewProc("CertOpenStore")
	procCertCloseStore                    = crypt32.NewProc("CertCloseStore")
	procCertAddEncodedCertificateToStore  = crypt32.NewProc("CertAddEncodedCertificateToStore")
	procCertEnumCertificatesInStore       = crypt32.NewProc("CertEnumCertificatesInStore")
	procCertDeleteCertificateFromStore    = crypt32.NewProc("CertDeleteCertificateFromStore")
	procCertFreeCertificateContext        = crypt32.NewProc("CertFreeCertificateContext")
	procCertGetNameStringW                = crypt32.NewProc("CertGetNameStringW")
	procCertGetCertificateContextProperty = crypt32.NewProc("CertGetCertificateContextProperty")
)

func openRootStore(readOnly bool) (uintptr, error) {
	name, err := syscall.UTF16PtrFromString("Root")
	if err != nil {
		return 0, err
	}
	flags := uintptr(certSystemStoreLocal)
	if readOnly {
		flags |= certStoreReadOnly
	}
	store, _, callErr := procCertOpenStore.Call(
		uintptr(certStoreProvSystemW),
		0,
		0,
		flags,
		uintptr(unsafe.Pointer(name)),
	)
	if store == 0 {
		return 0, fmt.Errorf("打开本机根证书存储失败：%v", callErr)
	}
	return store, nil
}

func closeRootStore(store uintptr) {
	if store != 0 {
		procCertCloseStore.Call(store, 0)
	}
}

func certSubjectName(ctx uintptr) (string, error) {
	size, _, _ := procCertGetNameStringW.Call(
		ctx,
		uintptr(certNameSimpleDisplay),
		0,
		0,
		0,
		0,
	)
	if size <= 1 {
		return "", fmt.Errorf("无法读取证书主题")
	}
	buf := make([]uint16, size)
	written, _, callErr := procCertGetNameStringW.Call(
		ctx,
		uintptr(certNameSimpleDisplay),
		0,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if written == 0 {
		return "", fmt.Errorf("读取证书主题失败：%v", callErr)
	}
	return syscall.UTF16ToString(buf), nil
}

func certSHA1Hash(ctx uintptr) ([]byte, error) {
	var digest [sha1.Size]byte
	size := uint32(len(digest))
	ok, _, callErr := procCertGetCertificateContextProperty.Call(
		ctx,
		uintptr(certSHA1HashPropID),
		uintptr(unsafe.Pointer(&digest[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 {
		return nil, fmt.Errorf("读取证书 SHA1 失败：%v", callErr)
	}
	if int(size) > len(digest) {
		return nil, fmt.Errorf("证书 SHA1 长度异常：%d", size)
	}
	return digest[:size], nil
}

func findRootCertificateByHash(target []byte) (bool, error) {
	store, err := openRootStore(true)
	if err != nil {
		return false, err
	}
	defer closeRootStore(store)

	var prev uintptr
	for {
		ctx, _, _ := procCertEnumCertificatesInStore.Call(store, prev)
		if ctx == 0 {
			return false, nil
		}
		hash, hashErr := certSHA1Hash(ctx)
		if hashErr == nil && bytes.Equal(hash, target) {
			procCertFreeCertificateContext.Call(ctx)
			return true, nil
		}
		prev = ctx
	}
}

func deleteRootCertificates(match func(uintptr) bool) (int, error) {
	store, err := openRootStore(false)
	if err != nil {
		return 0, err
	}
	defer closeRootStore(store)

	deleted := 0
	var prev uintptr
	for {
		ctx, _, _ := procCertEnumCertificatesInStore.Call(store, prev)
		if ctx == 0 {
			return deleted, nil
		}
		if !match(ctx) {
			prev = ctx
			continue
		}
		ok, _, callErr := procCertDeleteCertificateFromStore.Call(ctx)
		if ok == 0 {
			procCertFreeCertificateContext.Call(ctx)
			return deleted, fmt.Errorf("删除根证书失败：%v", callErr)
		}
		deleted++
		// The context was freed by CertDeleteCertificateFromStore and the
		// enumeration must restart.
		prev = 0
	}
}

func installRootCertificate(bundle *certificateBundle) error {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return fmt.Errorf("根证书为空")
	}
	store, err := openRootStore(false)
	if err != nil {
		return err
	}
	defer closeRootStore(store)

	ok, _, callErr := procCertAddEncodedCertificateToStore.Call(
		store,
		uintptr(x509ASNEncoding|pkcs7ASNEncoding),
		uintptr(unsafe.Pointer(&bundle.RootDER[0])),
		uintptr(len(bundle.RootDER)),
		uintptr(certStoreAddReplace),
		0,
	)
	if ok == 0 {
		return fmt.Errorf("信任本地证书失败：%v", callErr)
	}
	return nil
}

func rootCertificateInstalled(bundle *certificateBundle) bool {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return false
	}
	sum := sha1.Sum(bundle.RootDER)
	found, err := findRootCertificateByHash(sum[:])
	return err == nil && found
}

func removeRootCertificate(bundle *certificateBundle) error {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return nil
	}
	sum := sha1.Sum(bundle.RootDER)
	_, err := deleteRootCertificates(func(ctx uintptr) bool {
		hash, hashErr := certSHA1Hash(ctx)
		return hashErr == nil && bytes.Equal(hash, sum[:])
	})
	return err
}

// removeAllAppRootCertificates removes certificates left behind by earlier
// runs, including runs whose data directory has since been moved or deleted.
// This is why it matches on the fixed subject instead of a stored thumbprint.
func removeAllAppRootCertificates() error {
	_, err := deleteRootCertificates(func(ctx uintptr) bool {
		name, nameErr := certSubjectName(ctx)
		return nameErr == nil && name == appName+" Local CA"
	})
	return err
}
