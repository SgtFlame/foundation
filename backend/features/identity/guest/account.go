package guest

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/gin-gonic/gin"
)

// MaxAvatarBytes is the largest picture a guest keeps on their account
// (forge 68d-2), decoded.
const MaxAvatarBytes = 64 << 10

// accountRequest changes what the guest client's account page shows
// (forge 68d-2); a field left out is kept.
type accountRequest struct {
	Name      *string `json:"name"`
	Avatar    *string `json:"avatar"` // a data URL of a PNG, JPEG or WebP, or "" to remove
	Zone      *string `json:"zone"`
	Digest    *string `json:"digest"`    // hourly, daily, weekly or off
	DigestDay *int    `json:"digestDay"` // a weekly digest's day, 0 Sunday to 6 Saturday
}

// saveAccount sets a guest's name and picture, the same in every tenant
// (Q10), their time zone, and how often the mention digest comes (Q11:
// daily unless they change it).
func (s *Server) saveAccount(c *gin.Context) {
	if !onHost(c) {
		return
	}
	d := s.Deps()
	ctx := c.Request.Context()
	p, err := Authenticate(c.Request, d.Signer)
	if err != nil {
		code := "unauthenticated"
		if errors.Is(err, identity.ErrExpired) {
			code = "session_expired"
		}
		fail(c, http.StatusUnauthorized, code, "sign in first")
		return
	}
	var req accountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "bad_account", "send name, avatar, zone or digest")
		return
	}
	set := map[string]any{}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			fail(c, http.StatusBadRequest, "bad_name", "a name is 1 to 80 characters")
			return
		}
		set["display_name"] = name
	}
	if req.Avatar != nil {
		if err := CheckAvatar(*req.Avatar); err != nil {
			fail(c, http.StatusBadRequest, "bad_avatar", err.Error())
			return
		}
		set["avatar"] = *req.Avatar
	}
	if req.Zone != nil {
		if _, err := time.LoadLocation(*req.Zone); err != nil || *req.Zone == "" || *req.Zone == "Local" {
			fail(c, http.StatusBadRequest, "bad_zone", "a time zone is an IANA name such as Europe/Paris")
			return
		}
		set["zone"] = *req.Zone
	}
	if !digestSet(c, set, req.Digest, req.DigestDay) {
		return
	}
	var u identity.User
	if err := d.DB.WithContext(ctx).First(&u, p.UserID).Error; err != nil || u.Disabled {
		fail(c, http.StatusUnauthorized, "unauthenticated", "sign in first")
		return
	}
	if len(set) > 0 {
		if err := d.DB.WithContext(ctx).Model(&u).Updates(set).Error; err != nil {
			fail(c, http.StatusServiceUnavailable, "unavailable", "try again in a minute")
			return
		}
		_ = d.DB.WithContext(ctx).First(&u, p.UserID).Error
	}
	c.JSON(http.StatusOK, gin.H{"account": account(u)})
}

// CheckAvatar accepts "" or a data URL of a PNG, JPEG or WebP image of at
// most MaxAvatarBytes.
func CheckAvatar(v string) error {
	if v == "" {
		return nil
	}
	for _, kind := range []string{"png", "jpeg", "webp"} {
		prefix := "data:image/" + kind + ";base64,"
		if !strings.HasPrefix(v, prefix) {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(v[len(prefix):])
		if err != nil {
			return errors.New("the picture is not valid base64")
		}
		if len(raw) > MaxAvatarBytes {
			return errors.New("the picture is larger than 64 KB")
		}
		if !looksLike(kind, raw) {
			return errors.New("the picture is not the image it says it is")
		}
		return nil
	}
	return errors.New("a picture is a PNG, JPEG or WebP data URL")
}

// looksLike checks an image's first bytes.
func looksLike(kind string, b []byte) bool {
	switch kind {
	case "png":
		return len(b) > 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n"
	case "jpeg":
		return len(b) > 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff
	case "webp":
		return len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
	}
	return false
}

// digestSet adds a digest frequency and day to set, or answers 400.
func digestSet(c *gin.Context, set map[string]any, digest *string, day *int) bool {
	if digest != nil {
		switch *digest {
		case identity.DigestHourly, identity.DigestDaily, identity.DigestWeekly, identity.DigestOff:
			set["digest"] = *digest
		default:
			fail(c, http.StatusBadRequest, "bad_digest", "the digest is hourly, daily, weekly or off")
			return false
		}
	}
	if day != nil {
		if *day < 0 || *day > 6 {
			fail(c, http.StatusBadRequest, "bad_digest_day", "a day is 0 (Sunday) to 6 (Saturday)")
			return false
		}
		set["digest_day"] = *day
	}
	return true
}
