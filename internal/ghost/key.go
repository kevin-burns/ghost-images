package ghost

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	adminKeyShape   = regexp.MustCompile(`^[0-9a-f]{24}:[0-9a-f]{64}$`)
	contentKeyShape = regexp.MustCompile(`^[0-9a-f]{26}$`)
)

// Key is a Ghost API key. Printing one never shows it: the parts sit behind a pointer, so
// even %+v on a struct that holds a Key gives an address.
type Key struct{ parts *keyParts }

type keyParts struct {
	content string // set for a Content API key
	id      string // id and secret are set for an Admin API key or a staff access token
	secret  []byte
}

// ParseKey recognises a Content API key, an Admin API key or a staff access token by its
// shape. Its errors do not repeat the input.
func ParseKey(s string) (Key, error) {
	s = strings.TrimSpace(s)
	switch {
	case contentKeyShape.MatchString(s):
		return Key{&keyParts{content: s}}, nil
	case adminKeyShape.MatchString(s):
		id, secretHex, _ := strings.Cut(s, ":")
		secret, err := hex.DecodeString(secretHex)
		if err != nil {
			return Key{}, errors.New("the Admin API key is not valid hexadecimal")
		}
		return Key{&keyParts{id: id, secret: secret}}, nil
	}
	return Key{}, errors.New("not a Ghost API key: a Content API key is 26 hexadecimal characters, an Admin API key is 24, a colon and 64 more")
}

func (k Key) isAdmin() bool { return k.parts != nil && k.parts.id != "" }

func (k Key) String() string {
	switch {
	case k.parts == nil:
		return "no key"
	case k.isAdmin():
		return "Admin API key (hidden)"
	}
	return "Content API key (hidden)"
}

func (k Key) GoString() string { return k.String() }

// tokenLife is under the five minutes Ghost allows, to leave room for clocks that differ.
const tokenLife = 4 * time.Minute

// token makes the signed token (a JWT) that Ghost takes in place of an Admin API key.
func (k Key) token(now time.Time) string {
	enc := base64.RawURLEncoding
	// The id is hexadecimal, so neither part needs JSON escaping.
	head := fmt.Sprintf(`{"alg":"HS256","typ":"JWT","kid":"%s"}`, k.parts.id)
	claims := fmt.Sprintf(`{"iat":%d,"exp":%d,"aud":"/admin/"}`, now.Unix(), now.Add(tokenLife).Unix())
	signed := enc.EncodeToString([]byte(head)) + "." + enc.EncodeToString([]byte(claims))
	mac := hmac.New(sha256.New, k.parts.secret)
	mac.Write([]byte(signed))
	return signed + "." + enc.EncodeToString(mac.Sum(nil))
}
