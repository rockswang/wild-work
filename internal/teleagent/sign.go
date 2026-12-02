package teleagent

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// signRequest 计算 X-SuperAgent v1 签名（参考实现 ta_sign.py，证据层级=参考实现）：
//
//	seg3 = token.split(".")[2]
//	k1   = HMAC-SHA256(seg3, "superagent-auth-v1/{token}/{installId}/{ts}/{nonce}")
//	sig  = HMAC-SHA256(k1, "superagent-auth-v1\nPOST\n{path}\n{ts}\n{nonce}\n{appVersion}\n{sha256(body)}")
//
// 全部小写 hex；ts 为秒级 unix 时间；path 是**不含 host** 的完整路径
// （`/superCowork/sapi/api/v1/chat/completions`）。
//
// 注意：外层的 HMAC **密钥是 k1 的 hex 字符串字节**，不是 k1 的原始摘要——
// 参考实现 `hmac_hex(derived.encode(), outer)` 把 derived 的 hex 当 key，逐字节对齐。
func signRequest(token, installID, ts, nonce, appVersion, path string, body []byte) string {
	seg3 := token
	if len(splitToken(token)) == 3 {
		seg3 = splitToken(token)[2]
	}
	derived := hmacHex([]byte(seg3), "superagent-auth-v1/"+token+"/"+installID+"/"+ts+"/"+nonce)
	bodySum := sha256.Sum256(body)
	outer := "superagent-auth-v1\nPOST\n" + path + "\n" + ts + "\n" + nonce + "\n" +
		appVersion + "\n" + hex.EncodeToString(bodySum[:])
	return hmacHex([]byte(derived), outer)
}

func hmacHex(key []byte, msg string) string {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

// splitToken 按 `.` 切三段；用切片而不是 strings.Split，避免为一次签名分配整张表。
func splitToken(token string) []string {
	first := -1
	second := -1
	for i := 0; i < len(token); i++ {
		if token[i] != '.' {
			continue
		}
		if first < 0 {
			first = i
		} else if second < 0 {
			second = i
		} else {
			return nil // 多于两个点：不是 JWT 形态，调用方退回整串当 seg3
		}
	}
	if first < 0 || second < 0 {
		return nil
	}
	return []string{token[:first], token[first+1 : second], token[second+1:]}
}

// newUUID 生成 RFC4122 v4 形态的随机 UUID（nonce 与缺失的 installId 都用它）。
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败在正常系统上不可能发生；退回时间无关的固定串会破坏签名唯一性，
		// 因此这里 panic 比静默产生可预测 nonce 更安全。
		panic(fmt.Sprintf("teleagent: crypto/rand unavailable: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
