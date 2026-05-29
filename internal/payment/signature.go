package payment

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

func pallySignature(outSum, invID, apiToken string) string {
	sum := md5.Sum([]byte(outSum + ":" + invID + ":" + apiToken))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func heleketSignature(jsonBody []byte, apiKey string) string {
	encoded := base64.StdEncoding.EncodeToString(jsonBody)
	sum := md5.Sum([]byte(encoded + apiKey))
	return hex.EncodeToString(sum[:])
}

func cryptoBotSignature(rawBody []byte, token string) string {
	secret := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write(rawBody)
	return hex.EncodeToString(mac.Sum(nil))
}

func constantTimeEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
