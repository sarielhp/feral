package gmail

import (
	"fmt"
	"io"
	"net/http"
	"strings"
)

// jsonResponse builds the JSON response the fake Gmail transports in this
// package's tests serve, tied to the request that prompted it.
func jsonResponse(req *http.Request, code int, body string) *http.Response {
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", code, http.StatusText(code)),
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}
