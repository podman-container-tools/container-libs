package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/docker/distribution/registry/api/errcode"
	v2 "github.com/docker/distribution/registry/api/v2"
	"github.com/opencontainers/go-digest"
	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/image/v5/internal/private"
	"go.podman.io/image/v5/internal/set"
	"go.podman.io/image/v5/internal/signature"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/image/v5/types"
)

var _ private.ImageSource = (*dockerImageSource)(nil)

func TestDockerImageSourceReference(t *testing.T) {
	manifestPathRegex := regexp.MustCompile("^/v2/.*/manifests/latest$")

	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/":
			rw.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && manifestPathRegex.MatchString(r.URL.Path):
			rw.WriteHeader(http.StatusOK)
			// Empty body is good enough for this test
		default:
			require.FailNowf(t, "Unexpected request", "%v %v", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	registryURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	registry := registryURL.Host

	mirrorConfiguration := strings.ReplaceAll(
		`[[registry]]
prefix = "primary-override.example.com"
location = "@REGISTRY@/primary-override"

[[registry]]
location = "with-mirror.example.com"

[[registry.mirror]]
location = "@REGISTRY@/with-mirror"
`, "@REGISTRY@", registry)
	registriesConf := filepath.Join(t.TempDir(), "docker-image-src")
	err = os.WriteFile(registriesConf, []byte(mirrorConfiguration), 0o600)
	require.NoError(t, err)

	for _, c := range []struct{ input, physical string }{
		{registry + "/no-redirection/busybox:latest", registry + "/no-redirection/busybox:latest"},
		{"primary-override.example.com/busybox:latest", registry + "/primary-override/busybox:latest"},
		{"with-mirror.example.com/busybox:latest", registry + "/with-mirror/busybox:latest"},
	} {
		ref, err := ParseReference("//" + c.input)
		require.NoError(t, err, c.input)
		src, err := ref.NewImageSource(context.Background(), &types.SystemContext{
			RegistriesDirPath:           "/this/does/not/exist",
			DockerPerHostCertDirPath:    "/this/does/not/exist",
			SystemRegistriesConfPath:    registriesConf,
			DockerInsecureSkipTLSVerify: types.OptionalBoolTrue,
		})
		require.NoError(t, err, c.input)
		defer src.Close()

		// The observable behavior
		assert.Equal(t, "//"+c.input, src.Reference().StringWithinTransport(), c.input)
		assert.Equal(t, ref.StringWithinTransport(), src.Reference().StringWithinTransport(), c.input)
		// Also peek into internal state
		src2, ok := src.(*dockerImageSource)
		require.True(t, ok, c.input)
		assert.Equal(t, "//"+c.input, src2.logicalRef.StringWithinTransport(), c.input)
		assert.Equal(t, "//"+c.physical, src2.physicalRef.StringWithinTransport(), c.input)
	}
}

// testTimeoutError is a net.Error with configurable Timeout() for testing.
type testTimeoutError struct{ timeout bool }

func (e *testTimeoutError) Error() string   { return "test timeout error" }
func (e *testTimeoutError) Timeout() bool   { return e.timeout }
func (e *testTimeoutError) Temporary() bool { return false }

func TestIsMirrorTransientError(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		expected bool
	}{
		// UnexpectedHTTPStatusError: handleErrorResponse returns this for status codes outside 400–499.
		// getBlob wraps it with "fetching blob: ".
		{
			name:     "HTTP 500 from handleErrorResponse",
			err:      fmt.Errorf("fetching blob: %w", UnexpectedHTTPStatusError{StatusCode: 500, status: "500 Internal Server Error"}),
			expected: true,
		},
		{
			name:     "HTTP 503 from handleErrorResponse",
			err:      fmt.Errorf("fetching blob: %w", UnexpectedHTTPStatusError{StatusCode: 503, status: "503 Service Unavailable"}),
			expected: true,
		},
		{
			name:     "HTTP 404 is not transient",
			err:      UnexpectedHTTPStatusError{StatusCode: 404, status: "404 Not Found"},
			expected: false,
		},
		{
			name:     "HTTP 400 is not transient",
			err:      UnexpectedHTTPStatusError{StatusCode: 400, status: "400 Bad Request"},
			expected: false,
		},
		// Network timeout: makeRequest returns net.Error with Timeout() == true.
		{
			name:     "network timeout from makeRequest",
			err:      &testTimeoutError{timeout: true},
			expected: true,
		},
		{
			name:     "network error without timeout",
			err:      &testTimeoutError{timeout: false},
			expected: false,
		},
		{
			name:     "wrapped network timeout",
			err:      fmt.Errorf("making request: %w", &testTimeoutError{timeout: true}),
			expected: true,
		},
		{
			name:     "plain error",
			err:      fmt.Errorf("something unrelated"),
			expected: false,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.expected, isMirrorTransientError(c.err))
		})
	}
}

func TestIsMirrorFallbackError(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		expected bool
	}{
		// BLOB_UNKNOWN: registryHTTPResponseToError → handleErrorResponse → parseHTTPErrorResponse
		// returns errcode.Error{Code: v2.ErrorCodeBlobUnknown}. getBlob wraps with "fetching blob: ".
		{
			name:     "BLOB_UNKNOWN from registry",
			err:      fmt.Errorf("fetching blob: %w", errcode.Error{Code: v2.ErrorCodeBlobUnknown, Message: "blob unknown to registry"}),
			expected: true,
		},
		// TOO_MANY_REQUESTS: parseHTTPErrorResponse returns this for HTTP 429,
		// or the detailsErr path in handleErrorResponse produces it.
		{
			name:     "TOO_MANY_REQUESTS from registry",
			err:      fmt.Errorf("fetching blob: %w", errcode.ErrorCodeTooManyRequests.WithMessage("rate limit exceeded")),
			expected: true,
		},
		// MANIFEST_UNKNOWN should not trigger fallback — it means the image doesn't exist,
		// not just the blob.
		{
			name:     "MANIFEST_UNKNOWN is not fallback",
			err:      errcode.Error{Code: v2.ErrorCodeManifestUnknown, Message: "manifest unknown"},
			expected: false,
		},
		// UnexpectedHTTPStatusError is not matched — for regular blobs, handleErrorResponse
		// never produces it for 4xx.
		{
			name:     "UnexpectedHTTPStatusError 404 is not fallback",
			err:      UnexpectedHTTPStatusError{StatusCode: 404, status: "404 Not Found"},
			expected: false,
		},
		{
			name:     "plain error",
			err:      fmt.Errorf("something unrelated"),
			expected: false,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.expected, isMirrorFallbackError(c.err))
		})
	}
}

func TestSimplifyContentType(t *testing.T) {
	for _, c := range []struct{ input, expected string }{
		{"", ""},
		{"application/json", "application/json"},
		{"application/json;charset=utf-8", "application/json"},
		{"application/json; charset=utf-8", "application/json"},
		{"application/json ; charset=utf-8", "application/json"},
		{"application/json\t;\tcharset=utf-8", "application/json"},
		{"application/json    ;charset=utf-8", "application/json"},
		{`application/json; charset="utf-8"`, "application/json"},
		{"completely invalid", ""},
	} {
		out := simplifyContentType(c.input)
		assert.Equal(t, c.expected, out, c.input)
	}
}

func readNextStream(streams chan io.ReadCloser, errs chan error) ([]byte, error) {
	select {
	case r := <-streams:
		if r == nil {
			return nil, nil
		}
		defer r.Close()
		return io.ReadAll(r)
	case err := <-errs:
		return nil, err
	}
}

type verifyGetBlobAtData struct {
	expectedData  []byte
	expectedError error
}

func verifyGetBlobAtOutput(t *testing.T, streams chan io.ReadCloser, errs chan error, expected []verifyGetBlobAtData) {
	for _, c := range expected {
		data, err := readNextStream(streams, errs)
		assert.Equal(t, c.expectedData, data)
		assert.Equal(t, c.expectedError, err)
	}
}

func TestDockerImageSourceGetBlobAt(t *testing.T) {
	blob := []byte("0123456789")
	blobDigest := digest.FromBytes(blob)
	blobPathRegex := regexp.MustCompile("^/v2/.*/blobs/" + blobDigest.String() + "$")

	// A server that ignores all Range headers
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/":
			rw.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/busybox/manifests/latest":
			rw.WriteHeader(http.StatusOK) // Empty body is good enough for this test
		case r.Method == http.MethodGet && blobPathRegex.MatchString(r.URL.Path):
			_, err := rw.Write(blob)
			assert.NoError(t, err)
		default:
			assert.Fail(t, "Unexpected request", "%v %v", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	registryURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	ref, err := ParseReference("//" + registryURL.Host + "/busybox:latest")
	require.NoError(t, err)
	src, err := ref.NewImageSource(context.Background(), &types.SystemContext{
		DockerInsecureSkipTLSVerify: types.OptionalBoolTrue,
	})
	require.NoError(t, err)
	defer src.Close()

	for _, c := range []struct {
		chunks   []private.ImageSourceChunk
		expected []verifyGetBlobAtData // nil if FullBlobResponseError is expected
	}{
		{[]private.ImageSourceChunk{{Offset: 0, Length: 4}}, []verifyGetBlobAtData{{[]byte("0123"), nil}, {[]byte(nil), nil}}},    // A prefix
		{[]private.ImageSourceChunk{{Offset: 0, Length: math.MaxUint64}}, []verifyGetBlobAtData{{blob, nil}, {[]byte(nil), nil}}}, // The whole blob
		{[]private.ImageSourceChunk{{Offset: 2, Length: 3}}, nil},
		{[]private.ImageSourceChunk{{Offset: 0, Length: 2}, {Offset: 5, Length: 2}}, nil},
	} {
		streams, errs, err := src.(private.ImageSource).GetBlobAt(context.Background(), types.BlobInfo{Digest: blobDigest, Size: int64(len(blob))}, c.chunks)
		if c.expected == nil {
			assert.Equal(t, private.FullBlobResponseError{}, err, c.chunks)
			continue
		}
		require.NoError(t, err, c.chunks)
		verifyGetBlobAtOutput(t, streams, errs, c.expected)
	}
}

// TestGetBlobAtMirrorFallbackFullBlob: mirror fails Range with 503; primary ignores Range and
// returns HTTP 200. Fallback must return a bare FullBlobResponseError and switch to primary so a
// subsequent offset-0 GetBlobAt succeeds against primary (not the failed mirror).
func TestGetBlobAtMirrorFallbackFullBlob(t *testing.T) {
	blob := []byte("0123456789")
	blobDigest := digest.FromBytes(blob)
	blobPathRegex := regexp.MustCompile("^/v2/.*/blobs/" + regexp.QuoteMeta(blobDigest.String()) + "$")
	manifestPathRegex := regexp.MustCompile("^/v2/.*/manifests/latest$")

	handlePingOrManifest := func(rw http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && r.URL.Path == "/v2/" {
			rw.WriteHeader(http.StatusOK)
			return true
		}
		if r.Method == http.MethodGet && manifestPathRegex.MatchString(r.URL.Path) {
			rw.WriteHeader(http.StatusOK)
			return true
		}
		return false
	}

	mirrorBlobHits := 0
	mirror := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if handlePingOrManifest(rw, r) {
			return
		}
		if r.Method == http.MethodGet && blobPathRegex.MatchString(r.URL.Path) {
			mirrorBlobHits++
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		require.FailNowf(t, "Unexpected mirror request", "%v %v", r.Method, r.URL.Path)
	}))
	defer mirror.Close()

	primaryBlobHits := 0
	primary := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if handlePingOrManifest(rw, r) {
			return
		}
		if r.Method == http.MethodGet && blobPathRegex.MatchString(r.URL.Path) {
			primaryBlobHits++
			_, err := rw.Write(blob) // ignore Range -> 200 full body
			assert.NoError(t, err)
			return
		}
		require.FailNowf(t, "Unexpected primary request", "%v %v", r.Method, r.URL.Path)
	}))
	defer primary.Close()

	mirrorURL, err := url.Parse(mirror.URL)
	require.NoError(t, err)
	primaryURL, err := url.Parse(primary.URL)
	require.NoError(t, err)

	registriesConf := filepath.Join(t.TempDir(), "registries.conf")
	err = os.WriteFile(registriesConf, fmt.Appendf(nil, `
[[registry]]
location = %q

[[registry.mirror]]
location = %q
`, primaryURL.Host, mirrorURL.Host), 0o600)
	require.NoError(t, err)

	ref, err := ParseReference("//" + primaryURL.Host + "/busybox:latest")
	require.NoError(t, err)
	src, err := ref.NewImageSource(context.Background(), &types.SystemContext{
		SystemRegistriesConfPath:    registriesConf,
		DockerInsecureSkipTLSVerify: types.OptionalBoolTrue,
	})
	require.NoError(t, err)
	defer src.Close()

	srcPriv := src.(private.ImageSource)
	info := types.BlobInfo{Digest: blobDigest, Size: int64(len(blob))}
	partial := []private.ImageSourceChunk{{Offset: 2, Length: 3}}

	_, _, err = srcPriv.GetBlobAt(context.Background(), info, partial)
	require.Equal(t, private.FullBlobResponseError{}, err)
	require.Greater(t, mirrorBlobHits, 0)
	require.Equal(t, 1, primaryBlobHits)

	dockerSrc, ok := src.(*dockerImageSource)
	require.True(t, ok)
	require.NotNil(t, dockerSrc.mirrorOverride)
	assert.Equal(t, primaryURL.Host, reference.Domain(dockerSrc.mirrorOverride.ref.ref))

	mirrorHitsAfterFallback := mirrorBlobHits
	streams, errs, err := srcPriv.GetBlobAt(context.Background(), info, []private.ImageSourceChunk{{Offset: 0, Length: math.MaxUint64}})
	require.NoError(t, err)
	verifyGetBlobAtOutput(t, streams, errs, []verifyGetBlobAtData{{blob, nil}, {nil, nil}})
	assert.Equal(t, 2, primaryBlobHits)
	assert.Equal(t, mirrorHitsAfterFallback, mirrorBlobHits) // offset-0 must not hit the failed mirror again
}

func TestSplitHTTP200ResponseToPartial(t *testing.T) {
	for _, c := range []struct {
		length   uint64
		expected []byte
	}{
		{4, []byte("1234")},
		{math.MaxUint64, []byte("123456789")},
	} {
		body := io.NopCloser(bytes.NewReader([]byte("123456789")))
		streams := make(chan io.ReadCloser)
		errs := make(chan error)
		go splitHTTP200ResponseToPartial(streams, errs, body, c.length)
		verifyGetBlobAtOutput(t, streams, errs, []verifyGetBlobAtData{{c.expected, nil}, {nil, nil}})
	}
}

func TestHandle206Response(t *testing.T) {
	body := io.NopCloser(bytes.NewReader([]byte("--AAA\r\n\r\n23\r\n--AAA\r\n\r\n5\r\n--AAA--")))
	defer body.Close()
	streams := make(chan io.ReadCloser)
	errs := make(chan error)
	chunks := []private.ImageSourceChunk{
		{Offset: 1, Length: 2},
		{Offset: 4, Length: 1},
	}
	mediaType := "multipart/form-data"
	params := map[string]string{
		"boundary": "AAA",
	}
	go handle206Response(streams, errs, body, chunks, mediaType, params)

	expected := []verifyGetBlobAtData{
		{[]byte("23"), nil},
		{[]byte("5"), nil},
		{[]byte(nil), nil},
	}
	verifyGetBlobAtOutput(t, streams, errs, expected)

	body = io.NopCloser(bytes.NewReader([]byte("HELLO")))
	defer body.Close()
	streams = make(chan io.ReadCloser)
	errs = make(chan error)
	chunks = []private.ImageSourceChunk{{Offset: 100, Length: 5}}
	mediaType = "text/plain"
	params = map[string]string{}
	go handle206Response(streams, errs, body, chunks, mediaType, params)

	expected = []verifyGetBlobAtData{
		{[]byte("HELLO"), nil},
		{[]byte(nil), nil},
	}
	verifyGetBlobAtOutput(t, streams, errs, expected)
}

type readerWithDataAndError struct {
	data []byte
	err  error
}

func (r *readerWithDataAndError) Read(p []byte) (int, error) {
	if r.data == nil {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = nil
	return n, r.err
}

func (r *readerWithDataAndError) Close() error {
	return nil
}

func TestBufferedNetworkReader(t *testing.T) {
	readErr := errors.New("read error")
	reader := makeBufferedNetworkReader(&readerWithDataAndError{
		data: bytes.Repeat([]byte("x"), 16*1024),
		err:  readErr,
	}, 1, 16*1024)
	defer reader.Close()

	buf := make([]byte, 4*1024)
	if n, err := reader.Read(nil); n != 0 || err != nil {
		t.Fatalf("Read(nil) = (%d, %v), want (0, nil)", n, err)
	}
	for range 4 {
		n, err := reader.Read(buf)
		if n != len(buf) || err != nil {
			t.Fatalf("Read() = (%d, %v), want (%d, nil)", n, err, len(buf))
		}
	}

	n, err := reader.Read(buf)
	if n != 0 || !errors.Is(err, readErr) {
		t.Fatalf("Read() = (%d, %v), want (0, %v)", n, err, readErr)
	}
	// The error is sticky, it is not masked by io.EOF on later reads.
	if _, err := reader.Read(buf); !errors.Is(err, readErr) {
		t.Fatalf("Read() = %v, want %v", err, readErr)
	}
}

func TestBufferedNetworkReaderMultipart(t *testing.T) {
	const boundary = "AAA"
	prefix := []byte("--" + boundary + "\r\n\r\n")
	body := append(prefix, bytes.Repeat([]byte("x"), 16*1024-len(prefix))...)
	reader := makeBufferedNetworkReader(&readerWithDataAndError{
		data: body,
		err:  errors.New("read error"),
	}, 1, 16*1024)
	defer reader.Close()

	mr := multipart.NewReader(bufio.NewReaderSize(reader, 4*1024), boundary)
	require.NotPanics(t, func() {
		part, err := mr.NextPart()
		require.NoError(t, err)
		require.NotNil(t, part)
	})
}

func TestParseMediaType(t *testing.T) {
	mediaType, params, err := parseMediaType("multipart/byteranges; boundary=CloudFront:3F750DE0752BEDE3882F7DBE80010D31")
	require.NoError(t, err)
	assert.Equal(t, mediaType, "multipart/byteranges")
	assert.Equal(t, params["boundary"], "CloudFront:3F750DE0752BEDE3882F7DBE80010D31")

	mediaType, params, err = parseMediaType("multipart/byteranges; boundary=00000000000061573284")
	require.NoError(t, err)
	assert.Equal(t, mediaType, "multipart/byteranges")
	assert.Equal(t, params["boundary"], "00000000000061573284")

	mediaType, params, err = parseMediaType("multipart/byteranges; foo=bar; bar=baz")
	require.NoError(t, err)
	assert.Equal(t, mediaType, "multipart/byteranges")
	assert.Equal(t, params["foo"], "bar")
	assert.Equal(t, params["bar"], "baz")

	// quoted symbols '@'
	_, params, err = parseMediaType("multipart/byteranges; boundary=\"@:\"")
	require.NoError(t, err)
	assert.Equal(t, params["boundary"], "@:")

	// unquoted '@'
	_, _, err = parseMediaType("multipart/byteranges; boundary=@")
	require.Error(t, err)
}

func TestIsSigstoreReferrerArtifactType(t *testing.T) {
	for _, c := range []struct {
		artifactType string
		expected     bool
	}{
		{"application/vnd.dev.cosign.artifact.sig.v1+json", true},
		// Other cosign / sigstore artifacts are not signatures.
		{"application/vnd.dev.cosign.artifact.att.v1+json", false},
		{"application/vnd.dev.cosign.artifact.sbom.v1+json", false},
		{"application/vnd.dev.sigstore.bundle.v0.3+json", false},
		{"application/vnd.dev.cosign.simplesigning.v1+json", false},
		{"application/spdx+json", false},
		{"application/vnd.cyclonedx+json", false},
		{"application/vnd.oci.image.manifest.v1+json", false},
		{"", false},
	} {
		t.Run(c.artifactType, func(t *testing.T) {
			assert.Equal(t, c.expected, isSigstoreReferrerArtifactType(c.artifactType))
		})
	}
}

func TestDeduplicateSigstoreSignatures(t *testing.T) {
	sigA := signature.SigstoreFromComponents("application/vnd.dev.cosign.simplesigning.v1+json", []byte("payload-a"), map[string]string{"key": "val-a"})
	sigB := signature.SigstoreFromComponents("application/vnd.dev.cosign.simplesigning.v1+json", []byte("payload-b"), map[string]string{"key": "val-b"})
	sigADup := signature.SigstoreFromComponents("application/vnd.dev.cosign.simplesigning.v1+json", []byte("payload-a"), map[string]string{"key": "val-a"})
	preExisting := signature.SimpleSigningFromBlob([]byte("pre-existing"))

	t.Run("no duplicates", func(t *testing.T) {
		sigs := []signature.Signature{preExisting, sigA, sigB}
		result := deduplicateSigstoreSignatures(sigs, 1)
		assert.Len(t, result, 3)
	})

	t.Run("duplicate across referrers and cosign tag", func(t *testing.T) {
		sigs := []signature.Signature{preExisting, sigA, sigB, sigADup}
		result := deduplicateSigstoreSignatures(sigs, 1)
		assert.Len(t, result, 3)
	})

	t.Run("pre-existing signatures preserved", func(t *testing.T) {
		sigs := []signature.Signature{preExisting, sigA}
		result := deduplicateSigstoreSignatures(sigs, 1)
		assert.Len(t, result, 2)
	})

	t.Run("all duplicates", func(t *testing.T) {
		sigs := []signature.Signature{sigA, sigADup, sigADup}
		result := deduplicateSigstoreSignatures(sigs, 0)
		assert.Len(t, result, 1)
	})
}

func TestAppendSignaturesFromReferrersArtifactTypeFilter(t *testing.T) {
	const testDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	spdxDigest := digest.Digest("sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd")
	attestationDigest := digest.Digest("sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	mismatchDigest := digest.Digest("sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	const invalidDigest = digest.Digest("sha256:abc/../../../v2/victim/manifests/latest")

	sigPayload := []byte(`{"critical":{"type":"cosign container image signature"}}`)
	layerDigest := digest.FromBytes(sigPayload)
	dssePayload := []byte(`{"payloadType":"application/vnd.in-toto+json"}`)
	dsseDigest := digest.FromBytes(dssePayload)

	cosignOCI1 := manifest.OCI1{
		Manifest: imgspecv1.Manifest{
			MediaType:    imgspecv1.MediaTypeImageManifest,
			ArtifactType: sigstoreReferrerArtifactType,
			Config: imgspecv1.Descriptor{
				MediaType: imgspecv1.MediaTypeEmptyJSON,
				Digest:    imgspecv1.DescriptorEmptyJSON.Digest,
				Size:      imgspecv1.DescriptorEmptyJSON.Size,
			},
			Subject: &imgspecv1.Descriptor{
				MediaType: imgspecv1.MediaTypeImageManifest,
				Digest:    testDigest,
				Size:      100,
			},
			Layers: []imgspecv1.Descriptor{
				{
					MediaType:   signature.SigstoreSignatureMIMEType,
					Digest:      layerDigest,
					Size:        int64(len(sigPayload)),
					Annotations: map[string]string{"dev.cosignproject.cosign/signature": "dGVzdA=="},
				},
				// A layer with a non-signature MIME type inside a signature artifact must be ignored.
				{
					MediaType: "application/vnd.dsse.envelope.v1+json",
					Digest:    dsseDigest,
					Size:      int64(len(dssePayload)),
				},
			},
		},
	}
	cosignManifest, err := json.Marshal(cosignOCI1)
	require.NoError(t, err)
	cosignDigest := digest.FromBytes(cosignManifest)

	// An artifact listed for testDigest but attached to a different manifest must be ignored.
	wrongSubjectOCI1 := cosignOCI1
	wrongSubjectOCI1.Subject = &imgspecv1.Descriptor{
		MediaType: imgspecv1.MediaTypeImageManifest,
		Digest:    "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		Size:      100,
	}
	wrongSubjectManifest, err := json.Marshal(wrongSubjectOCI1)
	require.NoError(t, err)
	wrongSubjectDigest := digest.FromBytes(wrongSubjectManifest)

	referrersIndex, err := json.Marshal(imgspecv1.Index{
		MediaType: imgspecv1.MediaTypeImageIndex,
		Manifests: []imgspecv1.Descriptor{
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       cosignDigest,
				Size:         int64(len(cosignManifest)),
				ArtifactType: sigstoreReferrerArtifactType,
			},
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       wrongSubjectDigest,
				Size:         int64(len(wrongSubjectManifest)),
				ArtifactType: sigstoreReferrerArtifactType,
			},
			// A manifest that does not match its digest must be ignored.
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       mismatchDigest,
				Size:         int64(len(cosignManifest)),
				ArtifactType: sigstoreReferrerArtifactType,
			},
			// An invalid digest must not be interpolated into a request path.
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       invalidDigest,
				Size:         100,
				ArtifactType: sigstoreReferrerArtifactType,
			},
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       spdxDigest,
				Size:         500,
				ArtifactType: "application/spdx+json",
			},
			// A cosign attestation shares the artifactType prefix with signatures but is not one.
			{
				MediaType:    imgspecv1.MediaTypeImageManifest,
				Digest:       attestationDigest,
				Size:         500,
				ArtifactType: "application/vnd.dev.cosign.artifact.att.v1+json",
			},
		},
	})
	require.NoError(t, err)

	var mu sync.Mutex
	requestedPaths := map[string]int{}

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths[r.URL.Path]++
		mu.Unlock()

		switch {
		case r.URL.Path == "/v2/":
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/referrers/"):
			w.Header().Set("Content-Type", imgspecv1.MediaTypeImageIndex)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(referrersIndex)
		case strings.Contains(r.URL.Path, "/manifests/"+cosignDigest.String()),
			strings.Contains(r.URL.Path, "/manifests/"+mismatchDigest.String()):
			w.Header().Set("Content-Type", imgspecv1.MediaTypeImageManifest)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cosignManifest)
		case strings.Contains(r.URL.Path, "/manifests/"+wrongSubjectDigest.String()):
			w.Header().Set("Content-Type", imgspecv1.MediaTypeImageManifest)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(wrongSubjectManifest)
		case strings.Contains(r.URL.Path, "victim"):
			t.Errorf("invalid digest was used in a request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.URL.Path, "/manifests/"+spdxDigest.String()):
			t.Error("SPDX manifest should not have been fetched")
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/manifests/"+attestationDigest.String()):
			t.Error("attestation manifest should not have been fetched")
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/blobs/"+dsseDigest.String()):
			t.Error("DSSE layer should not have been fetched")
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/blobs/"+layerDigest.String()):
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Docker-Content-Digest", layerDigest.String())
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(sigPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()

	registry := strings.TrimPrefix(s.URL, "http://")
	named, err := reference.ParseNormalizedNamed(registry + "/test/repo@" + testDigest)
	require.NoError(t, err)
	ref, err := newReference(named, false)
	require.NoError(t, err)

	client := &dockerClient{
		sys:                    &types.SystemContext{DockerInsecureSkipTLSVerify: types.OptionalBoolTrue},
		registry:               registry,
		scheme:                 "http",
		client:                 s.Client(),
		tokenCache:             map[string]*bearerToken{},
		reportedWarnings:       set.New[string](),
		useSigstoreAttachments: true,
	}
	client.detectPropertiesOnce.Do(func() {})

	src := &dockerImageSource{
		physicalRef: ref,
		c:           client,
	}

	instanceDigest := digest.Digest(testDigest)
	var sigs []signature.Signature
	fetched, err := src.appendSignaturesFromReferrers(context.Background(), &sigs, &instanceDigest)
	require.NoError(t, err)
	require.Len(t, fetched, 1)
	assert.Equal(t, layerDigest, fetched[0].Digest)

	require.Len(t, sigs, 1, "should find exactly one cosign signature")
	sigstoreSig, ok := sigs[0].(signature.Sigstore)
	require.True(t, ok)
	assert.Equal(t, signature.SigstoreSignatureMIMEType, sigstoreSig.UntrustedMIMEType())
	assert.Equal(t, sigPayload, sigstoreSig.UntrustedPayload())

	mu.Lock()
	defer mu.Unlock()
	for path := range requestedPaths {
		assert.NotContains(t, path, spdxDigest.String(), "SPDX referrer manifest should not be fetched")
		assert.NotContains(t, path, attestationDigest.String(), "attestation referrer manifest should not be fetched")
		assert.NotContains(t, path, dsseDigest.String(), "DSSE layer should not be fetched")
	}
}

// TestGetSignaturesWithFormatReferrers tests the interaction of the referrers and cosign tag read paths.
func TestGetSignaturesWithFormatReferrers(t *testing.T) {
	sigPayload := []byte(`{"critical":{"type":"cosign container image signature"}}`)
	layerDesc := imgspecv1.Descriptor{
		MediaType:   signature.SigstoreSignatureMIMEType,
		Digest:      digest.FromBytes(sigPayload),
		Size:        int64(len(sigPayload)),
		Annotations: map[string]string{"dev.cosignproject.cosign/signature": "dGVzdA=="},
	}
	// The cosign tag manifest, and a referrer artifact, both pointing at the same payload.
	cosignTagManifest, err := json.Marshal(manifest.OCI1{
		Manifest: imgspecv1.Manifest{
			MediaType: imgspecv1.MediaTypeImageManifest,
			Config:    imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeImageConfig, Digest: digest.FromBytes([]byte("{}")), Size: 2},
			Layers:    []imgspecv1.Descriptor{layerDesc},
		},
	})
	require.NoError(t, err)
	artifactManifest, err := json.Marshal(manifest.OCI1{
		Manifest: imgspecv1.Manifest{
			MediaType:    imgspecv1.MediaTypeImageManifest,
			ArtifactType: sigstoreReferrerArtifactType,
			Config:       imgspecv1.Descriptor{MediaType: imgspecv1.MediaTypeEmptyJSON, Digest: imgspecv1.DescriptorEmptyJSON.Digest, Size: imgspecv1.DescriptorEmptyJSON.Size},
			Layers:       []imgspecv1.Descriptor{layerDesc},
		},
	})
	require.NoError(t, err)
	artifactDigest := digest.FromBytes(artifactManifest)
	referrersIndex, err := json.Marshal(imgspecv1.Index{
		MediaType: imgspecv1.MediaTypeImageIndex,
		Manifests: []imgspecv1.Descriptor{{
			MediaType:    imgspecv1.MediaTypeImageManifest,
			Digest:       artifactDigest,
			Size:         int64(len(artifactManifest)),
			ArtifactType: sigstoreReferrerArtifactType,
		}},
	})
	require.NoError(t, err)

	const testDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cosignTag := strings.Replace(testDigest, ":", "-", 1) + ".sig"

	for _, tc := range []struct {
		name             string
		referrersStatus  int
		expectedBlobGets int
	}{
		{name: "referrers API error does not hide cosign tag signatures", referrersStatus: http.StatusForbidden, expectedBlobGets: 1},
		{name: "payload found via referrers is not fetched again from the cosign tag", referrersStatus: http.StatusOK, expectedBlobGets: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			blobGets := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/v2/":
					w.WriteHeader(http.StatusOK)
				case strings.Contains(r.URL.Path, "/referrers/"):
					w.Header().Set("Content-Type", imgspecv1.MediaTypeImageIndex)
					w.WriteHeader(tc.referrersStatus)
					if tc.referrersStatus == http.StatusOK {
						_, _ = w.Write(referrersIndex)
					}
				case strings.HasSuffix(r.URL.Path, "/manifests/"+artifactDigest.String()):
					w.Header().Set("Content-Type", imgspecv1.MediaTypeImageManifest)
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(artifactManifest)
				case strings.HasSuffix(r.URL.Path, "/manifests/"+cosignTag):
					w.Header().Set("Content-Type", imgspecv1.MediaTypeImageManifest)
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(cosignTagManifest)
				case strings.HasSuffix(r.URL.Path, "/blobs/"+layerDesc.Digest.String()):
					mu.Lock()
					blobGets++
					mu.Unlock()
					w.Header().Set("Content-Type", "application/octet-stream")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(sigPayload)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer s.Close()

			registry := strings.TrimPrefix(s.URL, "http://")
			named, err := reference.ParseNormalizedNamed(registry + "/test/repo@" + testDigest)
			require.NoError(t, err)
			ref, err := newReference(named, false)
			require.NoError(t, err)

			// An empty lookaside directory, so that the lookaside path finds nothing.
			signatureBase, err := url.Parse("file://" + t.TempDir())
			require.NoError(t, err)
			client := &dockerClient{
				sys:                    &types.SystemContext{DockerInsecureSkipTLSVerify: types.OptionalBoolTrue},
				registry:               registry,
				scheme:                 "http",
				client:                 s.Client(),
				tokenCache:             map[string]*bearerToken{},
				reportedWarnings:       set.New[string](),
				useSigstoreAttachments: true,
				signatureBase:          signatureBase,
			}
			client.detectPropertiesOnce.Do(func() {})
			src := &dockerImageSource{physicalRef: ref, c: client}

			sigs, err := src.GetSignaturesWithFormat(context.Background(), nil)
			require.NoError(t, err)
			require.Len(t, sigs, 1)
			sigstoreSig, ok := sigs[0].(signature.Sigstore)
			require.True(t, ok)
			assert.Equal(t, sigPayload, sigstoreSig.UntrustedPayload())
			assert.Equal(t, layerDesc.Annotations, sigstoreSig.UntrustedAnnotations())

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tc.expectedBlobGets, blobGets)
		})
	}
}
