package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
)

// cite_key 生成参数（FR-LIB-06：3-5 位 a-zA-Z，身份按大小写不敏感，空间耗尽升 4/5）。
const (
	citeKeyMinLen   = 3
	citeKeyMaxLen   = 5
	citeKeyAttempts = 50000 // 每长度尝试次数；3 位按 26^3 计，耗尽后升 4/5 位
)

const citeKeyAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// newCiteKey 生成库内唯一的 cite_key。
//
// 每轮先查库去重再返回；3 字母空间耗尽时升 4/5 字母。
func newCiteKey(tx *sql.Tx) (string, error) {
	for length := citeKeyMinLen; length <= citeKeyMaxLen; length++ {
		for range citeKeyAttempts {
			k := randomKey(length)
			var n int
			if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM papers WHERE cite_key = ?1 COLLATE NOCASE UNION ALL SELECT 1 FROM retired_cite_keys WHERE cite_key = ?1)", k).Scan(&n); err != nil {
				return "", fmt.Errorf("storage cite key check: %w", err)
			}
			if n == 0 {
				return k, nil
			}
		}
	}
	return "", errors.New("storage: cite_key 空间耗尽（26^5 全被占用）")
}

// randomKey 生成 n 位 a-zA-Z 随机串（非加密用途，gosec G404 已在配置豁免）。
func randomKey(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = citeKeyAlphabet[rand.IntN(len(citeKeyAlphabet))]
	}
	return string(b)
}
