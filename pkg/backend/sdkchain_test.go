package backend

// Tests through the real gRPC server and handler chain of the plugin SDK, as
// backend.Manage builds it. A direct call of Datasource skips the SDK's middlewares.

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
)

func isLogin(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/auth/token") }

func revServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// startSDKChain runs once: the SDK registers its metrics once per process.
var startSDKChain = sync.OnceValues(func() (*grpc.ClientConn, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := l.Addr().String()
	_ = l.Close()
	ds := NewDatasource()
	if _, err := backend.TestStandaloneServe(backend.ServeOpts{CheckHealthHandler: ds, QueryDataHandler: ds, CallResourceHandler: ds}, addr); err != nil {
		return nil, err
	}
	return grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
})

func sdkChain(t *testing.T) *grpc.ClientConn {
	t.Helper()
	conn, err := startSDKChain()
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// chainAnswers sends every kind of request with the header and returns the raw
// gRPC answers by name.
func chainAnswers(t *testing.T, conn *grpc.ClientConn, pc backend.PluginContext, header string) map[string]string {
	t.Helper()
	ctx, out := context.Background(), map[string]string{}
	add := func(name string, m proto.Message, err error) {
		b, mErr := proto.Marshal(m)
		if mErr != nil {
			t.Fatal(mErr)
		}
		out[name] = string(b) + fmt.Sprint(err)
	}
	for _, q := range []string{`{}`, `{"queryType":"siteHealth"}`, `{"siteName":["Wien"]}`} {
		r, err := pluginv2.NewDataClient(conn).QueryData(ctx, backend.ToProto().QueryDataRequest(&backend.QueryDataRequest{
			PluginContext: pc, Headers: map[string]string{header: "true"},
			Queries: []backend.DataQuery{{RefID: "A", TimeRange: fakeTimeRange, JSON: []byte(q)}}}))
		add("query "+q, r, err)
		if err == nil && r.Responses["A"] == nil {
			t.Errorf("%s: no response for the query itself", q)
		}
	}
	h, err := pluginv2.NewDiagnosticsClient(conn).CheckHealth(ctx, &pluginv2.CheckHealthRequest{
		PluginContext: backend.ToProto().PluginContext(pc), Headers: map[string]string{header: "true"}})
	add("health", h, err)
	for _, path := range []string{"sites", "issues"} {
		s, err := pluginv2.NewResourceClient(conn).CallResource(ctx, &pluginv2.CallResourceRequest{
			PluginContext: backend.ToProto().PluginContext(pc), Path: path, Url: path, Method: http.MethodGet,
			Headers: map[string]*pluginv2.StringList{header: {Values: []string{"true"}}}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.Recv()
		add("resource "+path, r, err)
	}
	return out
}

// Grafana asks for a capture of the upstream traffic with this header ("Download
// diagnostics"). The SDK would return the token and the answer of the token API.
func TestSec_R1_DiagnosticsCaptureCarriesNoSecret(t *testing.T) {
	const user, password, manual = "svc-account", "S3cret-Pw", "MANUAL-TOKEN"
	basic := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
	secrets := []string{"ISSUED-TOKEN", manual, password, basic, `Token\`, "X-Auth-Token", "auth/token"}

	upstreams := map[string]http.HandlerFunc{
		"normal": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"response":[{"issueId":"1","id":"1","siteId":"1","name":"Wien","siteName":"Wien"}]}`)
		},
		"echoes the headers": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Debug", r.Header.Get("X-Auth-Token"))
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, r.Header)
		},
		"redirects": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://other.example/?t="+r.Header.Get("X-Auth-Token"))
			w.WriteHeader(http.StatusFound)
		},
		"rejects the token": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
	}
	logins := map[string]map[string]string{
		"login":        {"username": user, "password": password},
		"manual token": {"apiToken": manual, "username": user, "password": password},
	}
	conn := sdkChain(t)
	id := int64(0)
	for upName, handler := range upstreams {
		srv := revServer(t, func(w http.ResponseWriter, r *http.Request) {
			if isLogin(r) {
				fmt.Fprint(w, `{"Token":"ISSUED-TOKEN"}`)
				return
			}
			handler(w, r)
		})
		for loginName, secure := range logins {
			for _, header := range []string{"X-Grafana-HAR-Capture", "http_X-Grafana-HAR-Capture"} {
				id++
				for call, answer := range chainAnswers(t, conn, secPC(1, id, fmt.Sprint("u", id), srv.URL, false, secure), header) {
					for _, s := range secrets {
						if i := strings.Index(answer, s); i >= 0 {
							t.Errorf("%s, %s, %s, %s: the answer contains %q: %.120q", upName, loginName, header, call, s, answer[max(0, i-60):])
							break
						}
					}
				}
			}
		}
	}
}

var tokenOnly = map[string]string{"apiToken": "t"}

// A panic would reach the user as "panic triggered: ..." and hide the cause.
func TestSec_R8_WrongTypeIsAnErrorInTheSDKChain(t *testing.T) {
	conn := sdkChain(t)
	pc := secPC(1, 1, "u", "https://h", false, tokenOnly)
	pc.DataSourceInstanceSettings.JSONData = []byte(`{"baseUrl":"https://h","serverName":1}`)
	for call, answer := range chainAnswers(t, conn, pc, "X-None") {
		if strings.Contains(answer, "panic") || !strings.Contains(answer, `jsonData.serverName must be a text`) {
			t.Errorf("%s: %q", call, answer)
		}
	}
}
