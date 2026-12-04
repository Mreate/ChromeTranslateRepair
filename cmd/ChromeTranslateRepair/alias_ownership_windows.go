package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type localAliasLease struct {
	Address        string `json:"address"`
	InterfaceIndex int    `json:"interface_index"`
	Created        int64  `json:"created"`
}

var localAliasLeasePath = filepath.Join(filepath.Dir(defaultRootLedgerPath()), "alias-lease.json")

func localAliasLeaseMatches(state aliasState, lease localAliasLease) bool {
	return lease.Address == localAliasIP && lease.Created != 0 && state.found && state.loopback &&
		state.index == lease.InterfaceIndex && state.created == lease.Created
}

func loadAliasLease() (localAliasLease, bool, error) {
	data, err := os.ReadFile(localAliasLeasePath)
	if os.IsNotExist(err) {
		return localAliasLease{}, false, nil
	}
	if err != nil {
		return localAliasLease{}, false, fmt.Errorf("读取回环别名租约失败：%w", err)
	}
	var lease localAliasLease
	if err := json.Unmarshal(data, &lease); err != nil {
		return localAliasLease{}, false, fmt.Errorf("解析回环别名租约失败：%w", err)
	}
	return lease, true, nil
}

func saveAliasLease(lease localAliasLease) error {
	if err := ensureMachineStateDir(filepath.Dir(localAliasLeasePath)); err != nil {
		return err
	}
	data, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(localAliasLeasePath, data, 0600)
}

func clearAliasLease() error {
	if err := os.Remove(localAliasLeasePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除回环别名租约失败：%w", err)
	}
	return nil
}
