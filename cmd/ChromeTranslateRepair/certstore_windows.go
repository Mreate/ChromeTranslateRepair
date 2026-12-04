package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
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

	certSHA1HashPropID = 3 // CERT_SHA1_HASH_PROP_ID
)

var (
	crypt32 = syscall.NewLazyDLL("crypt32.dll")

	procCertOpenStore                     = crypt32.NewProc("CertOpenStore")
	procCertCloseStore                    = crypt32.NewProc("CertCloseStore")
	procCertAddEncodedCertificateToStore  = crypt32.NewProc("CertAddEncodedCertificateToStore")
	procCertEnumCertificatesInStore       = crypt32.NewProc("CertEnumCertificatesInStore")
	procCertDeleteCertificateFromStore    = crypt32.NewProc("CertDeleteCertificateFromStore")
	procCertFreeCertificateContext        = crypt32.NewProc("CertFreeCertificateContext")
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

func enumerationComplete(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.Errno(0x80092004) || errno == syscall.Errno(18) // CRYPT_E_NOT_FOUND / ERROR_NO_MORE_FILES
}

func deleteRootCertificates(match func(uintptr) (bool, error)) (int, error) {
	store, err := openRootStore(false)
	if err != nil {
		return 0, err
	}
	defer closeRootStore(store)

	deleted := 0
	var prev uintptr
	for {
		ctx, _, enumErr := procCertEnumCertificatesInStore.Call(store, prev)
		if ctx == 0 {
			if enumerationComplete(enumErr) {
				return deleted, nil
			}
			return deleted, fmt.Errorf("枚举根证书失败：%v", enumErr)
		}
		matched, matchErr := match(ctx)
		if matchErr != nil {
			procCertFreeCertificateContext.Call(ctx)
			return deleted, matchErr
		}
		if !matched {
			prev = ctx
			continue
		}
		ok, _, callErr := procCertDeleteCertificateFromStore.Call(ctx)
		if ok == 0 {
			// CertDeleteCertificateFromStore releases the context even when it
			// reports failure; freeing it again here corrupts the store heap.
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
	// Record ownership in an administrator-only ledger before changing the
	// trust store. A crash after this point remains safely cleanable.
	if err := recordRootOwnership(bundle); err != nil {
		return fmt.Errorf("记录根证书所有权失败：%w", err)
	}
	store, err := openRootStore(false)
	if err != nil {
		_ = forgetRootOwnership(bundle)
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
		_ = forgetRootOwnership(bundle)
		return fmt.Errorf("信任本地证书失败：%v", callErr)
	}
	return nil
}

func removeRootCertificate(bundle *certificateBundle) error {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return nil
	}
	sum := sha1.Sum(bundle.RootDER)
	_, err := deleteRootCertificates(func(ctx uintptr) (bool, error) {
		hash, hashErr := certSHA1Hash(ctx)
		if hashErr != nil {
			return false, hashErr
		}
		return bytes.Equal(hash, sum[:]), nil
	})
	if err != nil {
		return err
	}
	return forgetRootOwnership(bundle)
}

// removeAllAppRootCertificates deletes only roots whose exact thumbprints were
// recorded by this application in its administrator-only ownership ledger.
// Subject names are deliberately not used as ownership evidence.
func rootHashMatches(hashes map[string]bool, hash []byte) bool {
	return hashes[hex.EncodeToString(hash)]
}

func removeAllAppRootCertificates() error {
	hashes, err := ownedRootSHA1Hashes()
	if err != nil {
		return err
	}
	if len(hashes) == 0 {
		return nil
	}
	_, err = deleteRootCertificates(func(ctx uintptr) (bool, error) {
		hash, hashErr := certSHA1Hash(ctx)
		if hashErr != nil {
			return false, hashErr
		}
		return rootHashMatches(hashes, hash), nil
	})
	if err != nil {
		return err
	}
	return clearRootOwnership()
}
