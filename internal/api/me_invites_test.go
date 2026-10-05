package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
)

func doMyInviteRequest(handler gin.HandlerFunc, method, target, authorization string, principal auth.Principal) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, target, nil)
	if authorization != "" {
		c.Request.Header.Set("Authorization", authorization)
	}
	c.Params = gin.Params{{Key: "invite_id", Value: "inv-1"}}
	c.Set(principalContextKey, principal)
	handler(c)
	return rec
}

func TestListMyInvitesHandler(t *testing.T) {
	t.Run("an unattributed token is refused", func(t *testing.T) {
		rec := doMyInviteRequest(listMyInvitesHandler(Deps{}), http.MethodGet, "/api/v1/me/invites", "", auth.Principal{})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("without GitHub sign-in configured the list is empty, not null", func(t *testing.T) {
		rec := doMyInviteRequest(listMyInvitesHandler(Deps{}), http.MethodGet, "/api/v1/me/invites", "", auth.Principal{UserID: "u1"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body struct {
			Data []myInvite `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Data == nil || len(body.Data) != 0 {
			t.Fatalf("body = %s, want {\"data\":[]}", rec.Body.String())
		}
	})
}

func TestMyInviteAnswers(t *testing.T) {
	handlers := map[string]gin.HandlerFunc{
		"accept":  acceptMyInviteHandler(Deps{}),
		"decline": declineMyInviteHandler(Deps{}),
	}
	for name, h := range handlers {
		t.Run(name+" refuses a bearer token", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "Bearer cgt_x", auth.Principal{UserID: "u1"})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
		t.Run(name+" refuses an unattributed principal", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "", auth.Principal{})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
		t.Run(name+" is not found without GitHub sign-in configured", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "", auth.Principal{UserID: "u1"})
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", rec.Code)
			}
		})
	}
}
