package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/guardana/control/internal/notice"
)

// NoticeKind is the kind every notice names; a reader refuses any other.
const NoticeKind = notice.NoticeKind

// The sources a notice comes from.
const (
	SourceFinding = notice.SourceFinding
	SourceHeld    = notice.SourceHeld
)

// expiresLayout is the one spelling of expires_at: UTC, to the second.
const expiresLayout = notice.ExpiresLayout

// Notice is one notifier/v1alpha1 notice.
type Notice = notice.Notice

// NoticeRefusal is a notice ReadNotice refuses, naming the member it refuses
// over. errors.Is matches it as ErrNotice.
type NoticeRefusal = notice.Refusal

// NoticeID is the notice id of one delivery key from source in one tenant
// and project.
func NoticeID(tenant, project, source, key string) string {
	return notice.ID(tenant, project, source, key)
}

// HeldKey is the delivery key of a held call: its approval id and ":held",
// which no finding key ends in.
func HeldKey(approvalID string) string { return notice.HeldKey(approvalID) }

// MarshalNotice fills in the kind and the notice id and returns the canonical
// line, newline included, refusing a notice ReadNotice would refuse.
func MarshalNotice(n Notice) ([]byte, error) { return notice.MarshalNotice(n) }

// ReadNotice reads one notice line, its newline optional, and refuses with a
// NoticeRefusal anything it does not read exactly.
func ReadNotice(line []byte) (Notice, error) { return notice.ReadNotice(line) }

// ReceiverWindow is how far a signature's timestamp may stand from the
// receiver's clock, either way, before the receiver refuses it.
const ReceiverWindow = 300 * time.Second

// SignedString is what the signature covers: "v1.", the timestamp in
// decimal seconds, ".", and the body exactly as sent.
func SignedString(timestamp int64, body []byte) []byte {
	return append([]byte("v1."+strconv.FormatInt(timestamp, 10)+"."), body...)
}

// Signature is the X-Notice-Signature value: "v1=" and the lowercase hex
// HMAC-SHA256 under key of SignedString.
func Signature(key []byte, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(SignedString(timestamp, body))
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature is the receiver's check: the timestamp header is decimal
// seconds within ReceiverWindow of now, either way, and the signature header
// is the one key gives the timestamp and body. It refuses with ErrTimestamp,
// ErrWindow or ErrSignature.
func VerifySignature(key []byte, timestamp, signature string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || strconv.FormatInt(ts, 10) != timestamp {
		return ErrTimestamp
	}
	if d := now.Sub(time.Unix(ts, 0)); d > ReceiverWindow || d < -ReceiverWindow {
		return ErrWindow
	}
	if !hmac.Equal([]byte(signature), []byte(Signature(key, ts, body))) {
		return ErrSignature
	}
	return nil
}
