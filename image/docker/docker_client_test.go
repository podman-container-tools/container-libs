package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	digest "github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/internal/set"
	"go.podman.io/image/v5/internal/useragent"
	"go.podman.io/image/v5/types"
)

func TestDockerCertDir(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempRoot, "xdg"))

	nondefaultFullPath := filepath.Join(tempRoot, "nondefault", "full", "path")
	nondefaultPerHostDir := filepath.Join(tempRoot, "nondefault", "certs.d")
	const variableReference = "$HOME"
	rootPrefix := filepath.Join(tempRoot, "rootprefix")
	const registryHostPort = "thishostdefinitelydoesnotexist:5000"
	const registryHostPortVendorOverDocker = "thishostdefinitelydoesnotexist:5001"
	const registryHostPortDockerOnly = "thishostdefinitelydoesnotexist:5002"

	hostDirs := []string{
		"/etc/containers/certs.d",
		"/etc/docker/certs.d",
	}

	// Create RootForImplicitAbsolutePaths-prefixed locations.
	for _, d := range hostDirs {
		require.NoError(t, os.MkdirAll(filepath.Join(rootPrefix, d, registryHostPort), 0o755))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(rootPrefix, "/etc/docker/certs.d", registryHostPortVendorOverDocker), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(rootPrefix, "/usr/share/containers/certs.d", registryHostPortVendorOverDocker), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(rootPrefix, "/etc/docker/certs.d", registryHostPortDockerOnly), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(nondefaultPerHostDir, registryHostPort), 0o755))

	for _, c := range []struct {
		sys      *types.SystemContext
		hostPort string
		expected string
	}{
		// Work with nil SystemContext.
		{nil, registryHostPort, ""},
		// Work with empty SystemContext.
		{&types.SystemContext{}, registryHostPort, ""},
		// Full path overridden
		{&types.SystemContext{DockerCertPath: nondefaultFullPath}, registryHostPort, nondefaultFullPath},
		// Per-host path overridden
		{
			&types.SystemContext{DockerPerHostCertDirPath: nondefaultPerHostDir},
			registryHostPort,
			filepath.Join(nondefaultPerHostDir, registryHostPort),
		},
		// Both overridden
		{
			&types.SystemContext{
				DockerCertPath:           nondefaultFullPath,
				DockerPerHostCertDirPath: nondefaultPerHostDir,
			},
			registryHostPort,
			nondefaultFullPath,
		},
		// Root overridden
		{
			&types.SystemContext{RootForImplicitAbsolutePaths: rootPrefix},
			registryHostPort,
			filepath.Join(rootPrefix, "/etc/containers/certs.d", registryHostPort),
		},
		{
			&types.SystemContext{RootForImplicitAbsolutePaths: rootPrefix},
			registryHostPortVendorOverDocker,
			filepath.Join(rootPrefix, "/usr/share/containers/certs.d", registryHostPortVendorOverDocker),
		},
		{
			&types.SystemContext{RootForImplicitAbsolutePaths: rootPrefix},
			registryHostPortDockerOnly,
			filepath.Join(rootPrefix, "/etc/docker/certs.d", registryHostPortDockerOnly),
		},
		// Root and path overrides present simultaneously,
		{
			&types.SystemContext{
				DockerCertPath:               nondefaultFullPath,
				RootForImplicitAbsolutePaths: rootPrefix,
			},
			registryHostPort,
			nondefaultFullPath,
		},
		{
			&types.SystemContext{
				DockerPerHostCertDirPath:     nondefaultPerHostDir,
				RootForImplicitAbsolutePaths: rootPrefix,
			},
			registryHostPort,
			filepath.Join(nondefaultPerHostDir, registryHostPort),
		},
		// … and everything at once
		{
			&types.SystemContext{
				DockerCertPath:               nondefaultFullPath,
				DockerPerHostCertDirPath:     nondefaultPerHostDir,
				RootForImplicitAbsolutePaths: rootPrefix,
			},
			registryHostPort,
			nondefaultFullPath,
		},
		// No environment expansion happens in the overridden paths
		{&types.SystemContext{DockerCertPath: variableReference}, registryHostPort, variableReference},
		{
			&types.SystemContext{DockerPerHostCertDirPath: variableReference},
			registryHostPort,
			filepath.Join(variableReference, registryHostPort),
		},
	} {
		path, err := dockerCertDir(c.sys, c.hostPort)
		require.Equal(t, nil, err)
		assert.Equal(t, c.expected, path)
	}
}

// testTokenHTTPResponse creates just enough of a *http.Response to work with newBearerTokenFromHTTPResponseBody.
func testTokenHTTPResponse(t *testing.T, body string) *http.Response {
	requestURL, err := url.Parse("https://example.com/token")
	require.NoError(t, err)
	return &http.Response{
		Body: io.NopCloser(bytes.NewReader([]byte(body))),
		Request: &http.Request{
			Method: "",
			URL:    requestURL,
		},
	}
}

func TestBearerTokenReadFromHTTPResponseBody(t *testing.T) {
	for _, c := range []struct {
		input    string
		expected *bearerToken // or nil if a failure is expected
	}{
		{ // Invalid JSON
			input:    "IAmNotJson",
			expected: nil,
		},
		{ // "token"
			input:    `{"token":"IAmAToken","expires_in":100,"issued_at":"2018-01-01T10:00:02+00:00"}`,
			expected: &bearerToken{token: "IAmAToken", expirationTime: time.Unix(1514800802+100, 0)},
		},
		{ // "access_token"
			input:    `{"access_token":"IAmAToken","expires_in":100,"issued_at":"2018-01-01T10:00:02+00:00"}`,
			expected: &bearerToken{token: "IAmAToken", expirationTime: time.Unix(1514800802+100, 0)},
		},
		{ // Small expiry
			input:    `{"token":"IAmAToken","expires_in":1,"issued_at":"2018-01-01T10:00:02+00:00"}`,
			expected: &bearerToken{token: "IAmAToken", expirationTime: time.Unix(1514800802+60, 0)},
		},
	} {
		token := &bearerToken{}
		resp := testTokenHTTPResponse(t, c.input)
		err := token.readFromHTTPResponseBody(resp)
		resp.Body.Close()
		if c.expected == nil {
			assert.Error(t, err, c.input)
		} else {
			require.NoError(t, err, c.input)
			assert.Equal(t, c.expected.token, token.token, c.input)
			assert.True(t, c.expected.expirationTime.Equal(token.expirationTime),
				"expected [%s] to equal [%s], it did not", token.expirationTime, c.expected.expirationTime)
		}
	}
}

func TestBearerTokenReadFromHTTPResponseBodyIssuedAtZero(t *testing.T) {
	zeroTime := time.Time{}.Format(time.RFC3339)
	now := time.Now()
	tokenBlob := fmt.Sprintf(`{"token":"IAmAToken","expires_in":100,"issued_at":"%s"}`, zeroTime)
	token := &bearerToken{}
	resp := testTokenHTTPResponse(t, tokenBlob)
	err := token.readFromHTTPResponseBody(resp)
	resp.Body.Close()
	require.NoError(t, err)
	expectedExpiration := now.Add(time.Duration(100) * time.Second)
	require.False(t, token.expirationTime.Before(expectedExpiration),
		"expected [%s] not to be before [%s]", token.expirationTime, expectedExpiration)
}

func TestUserAgent(t *testing.T) {
	const sentinelUA = "sentinel/1.0"

	var expectedUA string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("User-Agent")
		assert.Equal(t, expectedUA, got)
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()

	for _, tc := range []struct {
		sys      *types.SystemContext
		expected string
	}{
		// Can't both test nil and set DockerInsecureSkipTLSVerify :(
		// {nil, defaultUA},
		{&types.SystemContext{}, useragent.DefaultUserAgent},
		{&types.SystemContext{DockerRegistryUserAgent: sentinelUA}, sentinelUA},
	} {
		// For this test against localhost, we don't care.
		tc.sys.DockerInsecureSkipTLSVerify = types.OptionalBoolTrue

		registry := strings.TrimPrefix(s.URL, "http://")

		expectedUA = tc.expected
		if err := CheckAuth(context.Background(), tc.sys, "", "", registry); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

var registrySuseComResp = http.Response{
	Status:     "401 Unauthorized",
	StatusCode: http.StatusUnauthorized,
	Proto:      "HTTP/1.1",
	ProtoMajor: 1,
	ProtoMinor: 1,
	Header: map[string][]string{
		"Content-Length":                  {"145"},
		"Content-Type":                    {"application/json"},
		"Date":                            {"Fri, 26 Aug 2022 08:03:13 GMT"},
		"Docker-Distribution-Api-Version": {"registry/2.0"},
		// "Www-Authenticate":                {`Bearer realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="registry:catalog:*",error="insufficient_scope"`},
		"X-Content-Type-Options": {"nosniff"},
	},
	Request: nil,
}

func TestNeedsRetryOnInsuficientScope(t *testing.T) {
	resp := registrySuseComResp
	resp.Header["Www-Authenticate"] = []string{
		`Bearer realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="registry:catalog:*",error="insufficient_scope"`,
	}
	expectedScope := authScope{
		resourceType: "registry",
		remoteName:   "catalog",
		actions:      "*",
	}

	needsRetry, scope := needsRetryWithUpdatedScope(&resp)

	if !needsRetry {
		t.Fatal("Expected needing to retry")
	}

	if expectedScope != *scope {
		t.Fatalf("Got an invalid scope, expected '%q' but got '%q'", expectedScope, *scope)
	}
}

func TestNeedsRetryNoRetryWhenNoAuthHeader(t *testing.T) {
	resp := registrySuseComResp
	delete(resp.Header, "Www-Authenticate")

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)

	if needsRetry {
		t.Fatal("Expected no need to retry, as no Authentication headers are present")
	}
}

func TestNeedsRetryNoRetryWhenNoBearerAuthHeader(t *testing.T) {
	resp := registrySuseComResp
	resp.Header["Www-Authenticate"] = []string{
		`OAuth2 realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="registry:catalog:*"`,
	}

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)

	if needsRetry {
		t.Fatal("Expected no need to retry, as no bearer authentication header is present")
	}
}

func TestNeedsRetryNoRetryWhenNoErrorInBearer(t *testing.T) {
	resp := registrySuseComResp
	resp.Header["Www-Authenticate"] = []string{
		`Bearer realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="registry:catalog:*"`,
	}

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)

	if needsRetry {
		t.Fatal("Expected no need to retry, as no insufficient error is present in the authentication header")
	}
}

func TestNeedsRetryNoRetryWhenInvalidErrorInBearer(t *testing.T) {
	resp := registrySuseComResp
	resp.Header["Www-Authenticate"] = []string{
		`Bearer realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="registry:catalog:*,error="random_error"`,
	}

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)

	if needsRetry {
		t.Fatal("Expected no need to retry, as no insufficient_error is present in the authentication header")
	}
}

func TestNeedsRetryNoRetryWhenInvalidScope(t *testing.T) {
	resp := registrySuseComResp
	resp.Header["Www-Authenticate"] = []string{
		`Bearer realm="https://registry.suse.com/auth",service="SUSE Linux Docker Registry",scope="foo:bar",error="insufficient_scope"`,
	}

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)

	if needsRetry {
		t.Fatal("Expected no need to retry, as no insufficient_error is present in the authentication header")
	}
}

func TestNeedsNoRetry(t *testing.T) {
	resp := http.Response{
		Status:     "200 OK",
		StatusCode: http.StatusOK,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header: map[string][]string{
			"Apptime":                         {"D=49722"},
			"Content-Length":                  {"1683"},
			"Content-Type":                    {"application/json; charset=utf-8"},
			"Date":                            {"Fri, 26 Aug 2022 09:00:21 GMT"},
			"Docker-Distribution-Api-Version": {"registry/2.0"},
			"Link":                            {`</v2/_catalog?last=f35%2Fs2i-base&n=100>; rel="next"`},
			"Referrer-Policy":                 {"same-origin"},
			"Server":                          {"Apache"},
			"Strict-Transport-Security":       {"max-age=31536000; includeSubDomains; preload"},
			"Vary":                            {"Accept"},
			"X-Content-Type-Options":          {"nosniff"},
			"X-Fedora-Proxyserver":            {"proxy10.iad2.fedoraproject.org"},
			"X-Fedora-Requestid":              {"YwiLpHEhLsbSTugJblBF8QAAAEI"},
			"X-Frame-Options":                 {"SAMEORIGIN"},
			"X-Xss-Protection":                {"1; mode=block"},
		},
	}

	needsRetry, _ := needsRetryWithUpdatedScope(&resp)
	if needsRetry {
		t.Fatal("Got the need to retry, but none should be required")
	}
}

func TestNextPagePath(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://registry.example.com/v2/foo/tags/list?last=a", nil)
	for _, c := range []struct {
		link     string // "" means no Link header
		expected string
	}{
		{"", ""},
		{`<>; rel="next"`, ""},
		{`</v2/foo/tags/list?last=b&n=2>; rel="next"`, "/v2/foo/tags/list?last=b&n=2"},
		{`</v2/foo/tags/list>; rel="next"`, "/v2/foo/tags/list"},
		{`<?n=2>; rel="next"`, "/v2/foo/tags/list?n=2"},
		{`<list?last=b>; rel="next"`, "/v2/foo/tags/list?last=b"},
		{`</v2/foo%2Fbar/tags/list>; rel="next"`, "/v2/foo%2Fbar/tags/list"},
		{`<https://registry.example.com/v2/foo/tags/list?n=2>; rel="next"`, "/v2/foo/tags/list?n=2"},
		{`<https://user:pass@registry.example.com/v2/foo/tags/list?n=2>; rel="next"`, "/v2/foo/tags/list?n=2"},
		{`<https://other.example.com/next?page=2>; rel="next"`, "/next?page=2"},
		{`<http://registry.example.com/next?page=2>; rel="next"`, "/next?page=2"},
		{`<https://registry.example.com:5000/next?page=2>; rel="next"`, "/next?page=2"},
		{`</v2/_catalog?last=f35%2Fs2i-base&n=100>; rel="next"`, "/v2/_catalog?last=f35%2Fs2i-base&n=100"},
	} {
		res, err := nextPagePath(&http.Response{Request: req, Header: http.Header{"Link": {c.link}}})
		require.NoError(t, err, c.link)
		assert.Equal(t, c.expected, res, c.link)
	}

	for _, link := range []string{
		`<:invalid>; rel="next"`,
		`<urn:example:next>; rel="next"`,
	} {
		path, err := nextPagePath(&http.Response{Request: req, Header: http.Header{"Link": {link}}})
		assert.Error(t, err, link)
		assert.Empty(t, path, link)
	}
}

func TestParseRegistryWarningHeader(t *testing.T) {
	for _, c := range []struct{ header, expected string }{
		{"completely invalid", ""},
		{`299 - "trivial"`, "trivial"},
		{`100 - "not-299"`, ""},
		{`299 localhost "warn-agent set"`, ""},
		{`299 - "no-terminating-quote`, ""},
		{"299 - \"\x01 control\"", ""},
		{"299 - \"\\\x01 escaped control\"", ""},
		{"299 - \"e\\scaped\"", "escaped"},
		{"299 - \"non-UTF8 \xA1\xA2\"", "non-UTF8 \xA1\xA2"},
		{"299 - \"non-UTF8 escaped \\\xA1\\\xA2\"", "non-UTF8 escaped \xA1\xA2"},
		{"299 - \"UTF8 žluťoučký\"", "UTF8 žluťoučký"},
		{"299 - \"UTF8 \\\xC5\\\xBEluťoučký\"", "UTF8 žluťoučký"},
		{`299 - "unterminated`, ""},
		{`299 - "warning" "some-date"`, ""},
	} {
		res := parseRegistryWarningHeader(c.header)
		assert.Equal(t, c.expected, res, c.header)
	}
}

func TestGetBlobSize(t *testing.T) {
	for _, c := range []struct {
		headers  []string
		expected int64 // -1 if error expected
	}{
		{[]string{}, -1},
		{[]string{"0"}, 0},
		{[]string{"1"}, 1},
		{[]string{"0777"}, 777},  // Not interpreted as octal
		{[]string{"x"}, -1},      // Not a number: Go's response reader rejects such responses.
		{[]string{"1", "2"}, -1}, // Ambiguous: Go's response reader rejects such responses.
		{[]string{""}, -1},       // Empty header: Go's response reader rejects such responses.
		{[]string{"-1"}, -1},     // Negative: Go's response reader rejects such responses.
	} {
		var buf bytes.Buffer
		buf.WriteString("HTTP/1.1 200 OK\r\n")
		for _, v := range c.headers {
			buf.WriteString("Content-Length: ")
			buf.WriteString(v)
			buf.WriteString("\r\n")
		}
		buf.WriteString("\r\n")
		resp, err := http.ReadResponse(bufio.NewReader(&buf), nil)
		if err != nil {
			assert.Equal(t, int64(-1), c.expected)
		} else {
			res, err := getBlobSize(resp)
			resp.Body.Close()
			if c.expected == -1 {
				assert.Error(t, err, c.headers)
			} else {
				require.NoError(t, err, c.headers)
				assert.Equal(t, c.expected, res)
			}
		}
	}
}

func TestIsManifestUnknownError(t *testing.T) {
	// Mostly a smoke test; we can add more registries here if they need special handling.

	for _, c := range []struct{ name, response string }{
		{
			name: "docker.io when a tag in an _existing repo_ is not found",
			response: "HTTP/1.1 404 Not Found\r\n" +
				"Connection: close\r\n" +
				"Content-Length: 109\r\n" +
				"Content-Type: application/json\r\n" +
				"Date: Thu, 12 Aug 2021 20:51:32 GMT\r\n" +
				"Docker-Distribution-Api-Version: registry/2.0\r\n" +
				"Ratelimit-Limit: 100;w=21600\r\n" +
				"Ratelimit-Remaining: 100;w=21600\r\n" +
				"Strict-Transport-Security: max-age=31536000\r\n" +
				"\r\n" +
				"{\"errors\":[{\"code\":\"MANIFEST_UNKNOWN\",\"message\":\"manifest unknown\",\"detail\":{\"Tag\":\"this-does-not-exist\"}}]}\n",
		},
		{
			name: "registry.redhat.io/v2/this-does-not-exist/manifests/latest",
			response: "HTTP/1.1 404 Not Found\r\n" +
				"Connection: close\r\n" +
				"Content-Length: 53\r\n" +
				"Cache-Control: max-age=0, no-cache, no-store\r\n" +
				"Content-Type: application/json\r\n" +
				"Date: Thu, 13 Oct 2022 18:15:15 GMT\r\n" +
				"Expires: Thu, 13 Oct 2022 18:15:15 GMT\r\n" +
				"Pragma: no-cache\r\n" +
				"Server: Apache\r\n" +
				"Strict-Transport-Security: max-age=63072000; includeSubdomains; preload\r\n" +
				"X-Hostname: crane-tbr06.cran-001.prod.iad2.dc.redhat.com\r\n" +
				"\r\n" +
				"{\"errors\": [{\"code\": \"404\", \"message\": \"Not Found\"}]}\r\n",
		},
		{
			name: "registry.redhat.io/v2/rhosp15-rhel8/openstack-cron/manifests/sha256-8df5e60c42668706ac108b59c559b9187fa2de7e4e262e2967e3e9da35d5a8d7.sig",
			response: "HTTP/1.1 404 Not Found\r\n" +
				"Connection: close\r\n" +
				"Content-Length: 10\r\n" +
				"Accept-Ranges: bytes\r\n" +
				"Date: Thu, 13 Oct 2022 18:13:53 GMT\r\n" +
				"Server: AkamaiNetStorage\r\n" +
				"X-Docker-Size: -1\r\n" +
				"\r\n" +
				"Not found\r\n",
		},
		{
			name: "Harbor v2.10.2",
			response: "HTTP/1.1 404 Not Found\r\n" +
				"Content-Length: 153\r\n" +
				"Connection: keep-alive\r\n" +
				"Content-Type: application/json; charset=utf-8\r\n" +
				"Date: Wed, 08 May 2024 08:14:59 GMT\r\n" +
				"Server: nginx\r\n" +
				"Set-Cookie: sid=f617c257877837614ada2561513d6827; Path=/; HttpOnly\r\n" +
				"X-Request-Id: 1b151fb1-c943-4190-a9ce-5156ed5e3200\r\n" +
				"\r\n" +
				"{\"errors\":[{\"code\":\"NOT_FOUND\",\"message\":\"artifact test/alpine:sha256-443205b0cfcc78444321d56a2fe273f06e27b2c72b5058f8d7e975997d45b015.sig not found\"}]}\n",
		},
	} {
		resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader([]byte(c.response))), nil)
		require.NoError(t, err, c.name)
		defer resp.Body.Close()
		err = fmt.Errorf("wrapped: %w", registryHTTPResponseToError(resp))

		res := isManifestUnknownError(err)
		assert.True(t, res, "%s: %#v", c.name, err)
	}
}

func TestResolveRequestURLWithNamespaceProxy(t *testing.T) {
	for _, c := range []struct {
		name           string
		registry       string
		scheme         string
		path           string
		namespaceProxy string
		expected       string
	}{
		{
			name:           "no namespace proxy",
			registry:       "registry.example.com",
			scheme:         "https",
			path:           "/v2/library/nginx/manifests/latest",
			namespaceProxy: "",
			expected:       "https://registry.example.com/v2/library/nginx/manifests/latest",
		},
		{
			name:           "with namespace proxy for docker.io",
			registry:       "proxy.example.com",
			scheme:         "https",
			path:           "/v2/library/nginx/manifests/latest",
			namespaceProxy: "docker.io",
			expected:       "https://proxy.example.com/v2/library/nginx/manifests/latest?ns=docker.io",
		},
		{
			name:           "with namespace proxy for quay.io",
			registry:       "proxy.example.com",
			scheme:         "https",
			path:           "/v2/coreos/etcd/blobs/sha256:abc123",
			namespaceProxy: "quay.io",
			expected:       "https://proxy.example.com/v2/coreos/etcd/blobs/sha256:abc123?ns=quay.io",
		},
		{
			name:           "with namespace proxy and port",
			registry:       "proxy.example.com:5000",
			scheme:         "http",
			path:           "/v2/myimage/manifests/v1.0",
			namespaceProxy: "gcr.io",
			expected:       "http://proxy.example.com:5000/v2/myimage/manifests/v1.0?ns=gcr.io",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := &dockerClient{
				registry:       c.registry,
				scheme:         c.scheme,
				namespaceProxy: c.namespaceProxy,
			}
			result, err := client.resolveRequestURL(c.path)
			require.NoError(t, err)
			assert.Equal(t, c.expected, result.String())
		})
	}
}

// newTestDockerClient returns a dockerClient for a test server using handler, and a reference to a repository on that server.
func newTestDockerClient(t *testing.T, handler http.Handler) (*dockerClient, dockerReference) {
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	registry := strings.TrimPrefix(s.URL, "http://")
	ref, err := ParseReference("//" + registry + "/test/repo:latest")
	require.NoError(t, err)
	client := &dockerClient{
		sys:              &types.SystemContext{},
		registry:         registry,
		scheme:           "http",
		client:           s.Client(),
		tokenCache:       map[string]*bearerToken{},
		reportedWarnings: set.New[string](),
	}
	client.detectPropertiesOnce.Do(func() {}) // Use the values above instead of probing the server.
	return client, ref.(dockerReference)
}

func TestDockerClientGetReferrersFromTagSchema(t *testing.T) {
	sha256Digest := digest.FromString("subject")
	sha512Digest := digest.SHA512.FromString("subject")
	sha256Tag := "sha256-" + sha256Digest.Encoded()
	sha512Tag := "sha512-" + sha512Digest.Encoded()[:64]
	index := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[` +
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + digest.FromString("a").String() + `","size":1},` +
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + digest.FromString("b").String() + `","size":2}]}`
	manifestUnknown := `{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`

	for _, c := range []struct {
		subject     digest.Digest
		tag         string
		status      int
		contentType string
		body        string
		expected    int // Number of descriptors, or -1 if an error is expected
	}{
		{sha256Digest, sha256Tag, http.StatusOK, imgspecv1.MediaTypeImageIndex, index, 2},
		{sha512Digest, sha512Tag, http.StatusOK, imgspecv1.MediaTypeImageIndex, index, 2},
		{sha256Digest, sha256Tag, http.StatusOK, imgspecv1.MediaTypeImageIndex, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`, 0},
		{sha256Digest, sha256Tag, http.StatusNotFound, "application/json", manifestUnknown, 0},
		{sha256Digest, sha256Tag, http.StatusNotFound, "text/plain", "Not found", 0},                         // A plain 404, without an errcode payload
		{sha256Digest, sha256Tag, http.StatusOK, imgspecv1.MediaTypeImageManifest, `{"schemaVersion":2}`, 0}, // Not an index
		{sha256Digest, sha256Tag, http.StatusOK, imgspecv1.MediaTypeImageIndex, "invalid JSON", 0},
		{sha256Digest, sha256Tag, http.StatusInternalServerError, "text/plain", "", -1},
	} {
		client, ref := newTestDockerClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/v2/test/repo/manifests/"+c.tag, r.URL.Path)
			w.Header().Set("Content-Type", c.contentType)
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))
		res, err := client.getReferrersFromTagSchema(context.Background(), ref, c.subject)
		if c.expected == -1 {
			assert.Error(t, err, c.body)
		} else {
			require.NoError(t, err, c.body)
			assert.Len(t, res, c.expected, c.body)
		}
	}
}

// referrersTestResponse is a response of a test server for TestDockerClientGetReferrers.
type referrersTestResponse struct {
	status      int
	contentType string
	body        string
	link        string // "" if there is no Link header
}

func (r referrersTestResponse) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", r.contentType)
	if r.link != "" {
		w.Header().Set("Link", r.link)
	}
	w.WriteHeader(r.status)
	_, _ = w.Write([]byte(r.body))
}

// referrersTestIndex returns a 200 response with an image index containing descs.
func referrersTestIndex(t *testing.T, descs ...imgspecv1.Descriptor) referrersTestResponse {
	body, err := json.Marshal(imgspecv1.Index{
		Versioned: specs.Versioned{SchemaVersion: 2},
		MediaType: imgspecv1.MediaTypeImageIndex,
		Manifests: descs,
	})
	require.NoError(t, err)
	return referrersTestResponse{status: http.StatusOK, contentType: imgspecv1.MediaTypeImageIndex, body: string(body)}
}

func TestDockerClientGetReferrers(t *testing.T) {
	subject := digest.FromString("subject")
	apiPath := "/v2/test/repo/referrers/" + subject.String()
	tagPath := "/v2/test/repo/manifests/sha256-" + subject.Encoded()
	descA := imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeImageManifest, Digest: digest.FromString("a"), Size: 1, ArtifactType: "type/x"}
	descB := imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeImageManifest, Digest: digest.FromString("b"), Size: 1, ArtifactType: "type/y"}
	descTag := imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeImageManifest, Digest: digest.FromString("tag"), Size: 1, ArtifactType: "type/x"}
	descInvalid := imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeImageManifest, Digest: digest.Digest("sha256:../x"), Size: 1}
	withNext := func(r referrersTestResponse) referrersTestResponse {
		r.link = "<" + apiPath + `?page=2>; rel="next"`
		return r
	}
	notFound := referrersTestResponse{status: http.StatusNotFound, contentType: "text/plain"}
	html := referrersTestResponse{status: http.StatusOK, contentType: "text/html", body: "<html></html>"}
	status := func(s int) referrersTestResponse { return referrersTestResponse{status: s, contentType: "text/plain"} }

	for i, c := range []struct {
		page1, page2 referrersTestResponse
		artifactType string
		expected     []digest.Digest // nil if an error is expected
	}{
		{referrersTestIndex(t, descA, descB), notFound, "", []digest.Digest{descA.Digest, descB.Digest}},
		{referrersTestIndex(t, descA, descB), notFound, "type/x", []digest.Digest{descA.Digest, descB.Digest}},                  // The registry ignored the filter
		{withNext(referrersTestIndex(t, descA)), referrersTestIndex(t, descB), "", []digest.Digest{descA.Digest, descB.Digest}}, // Two pages
		{referrersTestIndex(t), notFound, "", []digest.Digest{}},
		{referrersTestIndex(t, descInvalid, descA), notFound, "", []digest.Digest{descInvalid.Digest, descA.Digest}},
		{notFound, notFound, "", []digest.Digest{descTag.Digest}}, // No API: use the tag schema
		{status(http.StatusMethodNotAllowed), notFound, "", []digest.Digest{descTag.Digest}},
		{status(http.StatusNotImplemented), notFound, "", []digest.Digest{descTag.Digest}},
		{html, notFound, "", []digest.Digest{descTag.Digest}},
		{notFound, notFound, "type/y", []digest.Digest{descTag.Digest}}, // The fallback tag does not support filtering
		{status(http.StatusUnauthorized), notFound, "", nil},
		{status(http.StatusForbidden), notFound, "", nil},
		{status(http.StatusInternalServerError), notFound, "", nil},
		{withNext(referrersTestIndex(t, descA)), html, "", nil},     // Only the first page can show that the API is not implemented
		{withNext(referrersTestIndex(t, descA)), notFound, "", nil}, // Same
	} {
		tagRequested := false
		client, ref := newTestDockerClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == apiPath && r.URL.Query().Get("page") == "":
				assert.Equal(t, c.artifactType, r.URL.Query().Get("artifactType"), i)
				c.page1.write(w)
			case r.URL.Path == apiPath && r.URL.Query().Get("page") == "2":
				c.page2.write(w)
			case r.URL.Path == tagPath:
				tagRequested = true
				referrersTestIndex(t, descTag).write(w)
			default:
				assert.Fail(t, "Unexpected request", "%d: %s", i, r.URL.String())
			}
		}))
		res, err := client.getReferrers(context.Background(), ref, subject, c.artifactType)
		if c.expected == nil {
			assert.Error(t, err, i)
			assert.False(t, tagRequested, i)
			continue
		}
		require.NoError(t, err, i)
		digests := []digest.Digest{}
		for _, desc := range res {
			digests = append(digests, desc.Digest)
		}
		assert.Equal(t, c.expected, digests, i)
	}

	// A fallback for one subject does not skip the API on the next lookup.
	otherSubject := digest.FromString("other subject")
	otherResponse := referrersTestIndex(t, descA)
	client, ref := newTestDockerClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/test/repo/referrers/"+otherSubject.String() {
			otherResponse.write(w)
			return
		}
		notFound.write(w)
	}))
	res, err := client.getReferrers(context.Background(), ref, subject, "")
	require.NoError(t, err)
	assert.Empty(t, res)
	res, err = client.getReferrers(context.Background(), ref, otherSubject, "")
	require.NoError(t, err)
	assert.Equal(t, []imgspecv1.Descriptor{descA}, res)

	// Limits
	descs := make([]imgspecv1.Descriptor, maxReferrers+1)
	for i := range descs {
		descs[i] = descA
	}
	for _, response := range []referrersTestResponse{
		withNext(referrersTestIndex(t)), // The next page is the same empty page, forever
		referrersTestIndex(t, descs...),
	} {
		client, ref := newTestDockerClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response.write(w)
		}))
		_, err := client.getReferrers(context.Background(), ref, subject, "")
		assert.Error(t, err)
	}

	// Invalid subject digest
	client, ref = newTestDockerClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Fail(t, "Unexpected request", r.URL.String())
	}))
	for _, invalid := range []digest.Digest{"invalid", "sha256:../../../etc/passwd"} {
		_, err := client.getReferrers(context.Background(), ref, invalid, "")
		assert.Error(t, err)
	}
}
