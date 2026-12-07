package keys

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// WebhookPrefix starts every webhook's secret.
const WebhookPrefix = "dbw_"

const SignatureHeader = "Durable-Signature"

const webhookDomain = "durablebrowsers webhook v1\x00"

// MintWebhook makes a webhook's secret for the webhook id ("w_…").
func MintWebhook(id string) (value string, hash []byte, err error) {
	s, _, err := secret()
	if err != nil {
		return "", nil, err
	}
	value = WebhookPrefix + strings.TrimPrefix(id, "w_") + "_" + s
	return value, WebhookKey(value), nil
}

func WebhookKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func SignWebhook(key []byte, at int64, body []byte) string {
	return "t=" + strconv.FormatInt(at, 10) + ",v1=" + hex.EncodeToString(webhookMAC(key, at, body))
}

func webhookMAC(key []byte, at int64, body []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(webhookDomain + strconv.FormatInt(at, 10) + "."))
	m.Write(body)
	return m.Sum(nil)
}

// A receiver also refuses a time too far from its clock, which this leaves to it.
func CheckWebhook(secret, header string, body []byte) (at int64, ok bool) {
	var sig []byte
	at = -1
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return 0, false
			}
			at = n
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil {
				return 0, false
			}
			sig = b
		}
	}
	if at < 0 || sig == nil {
		return 0, false
	}
	return at, hmac.Equal(sig, webhookMAC(WebhookKey(secret), at, body))
}
