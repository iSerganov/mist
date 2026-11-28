package station

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iSerganov/mist"
	"github.com/stretchr/testify/suite"
)

const testToken = "s3cret"

type HTTPSuite struct {
	suite.Suite
	st  *Station
	srv *httptest.Server
}

func TestHTTPSuite(t *testing.T) { suite.Run(t, new(HTTPSuite)) }

func (s *HTTPSuite) SetupTest()    { s.reset() }
func (s *HTTPSuite) SetupSubTest() { s.reset() }

func (s *HTTPSuite) reset() {
	s.st = New(nil, nil, mist.Text("first"))
	s.srv = httptest.NewServer(s.st.Handler(testToken))
	s.T().Cleanup(s.srv.Close)
}

func (s *HTTPSuite) TestOnlyTheAdminChangesTheMessage() {
	admin := "Bearer " + testToken
	tests := []struct {
		title, auth, body string
		status            int
		want              string
	}{
		{"no credentials", "", "hijack", http.StatusUnauthorized, "first"},
		{"a wrong token", "Bearer guess", "hijack", http.StatusUnauthorized, "first"},
		{"the token under another scheme", "Basic " + testToken, "hijack", http.StatusUnauthorized, "first"},
		{"an empty message", admin, "", http.StatusBadRequest, "first"},
		{"a body over the cap", admin, strings.Repeat("x", maxMessage+1), http.StatusRequestEntityTooLarge, "first"},
		{"the admin", admin, "second", http.StatusNoContent, "second"},
	}
	for _, tc := range tests {
		s.Run(tc.title, func() {
			req, err := http.NewRequest(http.MethodPut, s.srv.URL+"/admin/message", strings.NewReader(tc.body))
			s.Require().NoError(err)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			resp, err := http.DefaultClient.Do(req)
			s.Require().NoError(err)
			s.Require().NoError(resp.Body.Close())

			s.Equal(tc.status, resp.StatusCode)
			s.Equal(tc.want, string(s.st.Message().Data))
		})
	}
}
