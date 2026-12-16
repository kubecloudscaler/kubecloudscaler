// Package testutil provides a fake GCP Compute REST backend for tests.
package testutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"

	compute "cloud.google.com/go/compute/apiv1"
	"google.golang.org/api/option"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	gcpUtils "github.com/kubecloudscaler/kubecloudscaler/pkg/gcp/utils"
)

// Request is a request received by FakeCompute.
type Request struct {
	Method string
	Path   string
	Body   string
}

type response struct {
	status int
	body   []byte
}

// FakeCompute serves canned Compute REST responses keyed by "METHOD path" and records every request.
// Unregistered routes answer 404.
type FakeCompute struct {
	server *httptest.Server

	mu       sync.Mutex
	routes   map[string]response
	requests []Request
}

// NewFakeCompute starts a fake Compute REST server. Call Close when done.
func NewFakeCompute() *FakeCompute {
	f := &FakeCompute{routes: map[string]response{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// Close shuts the server down.
func (f *FakeCompute) Close() { f.server.Close() }

// Handle registers a 200 response with msg encoded as Compute REST JSON.
// If msg cannot be encoded, the route answers 500 so the calling test fails visibly.
func (f *FakeCompute) Handle(method, path string, msg proto.Message) {
	body, err := protojson.Marshal(msg)
	if err != nil {
		f.set(method, path, response{
			status: http.StatusInternalServerError,
			body:   fmt.Appendf(nil, `{"error":{"code":500,"message":%q}}`, "testutil: marshal: "+err.Error()),
		})
		return
	}
	f.set(method, path, response{status: http.StatusOK, body: body})
}

// HandleError registers an error response with the given HTTP status.
func (f *FakeCompute) HandleError(method, path string, status int) {
	body := fmt.Appendf(nil, `{"error":{"code":%d,"message":"fake error"}}`, status)
	f.set(method, path, response{status: status, body: body})
}

func (f *FakeCompute) set(method, path string, r response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[method+" "+path] = r
}

// Requests returns the recorded requests matching method and path.
func (f *FakeCompute) Requests(method, path string) []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Request
	for _, r := range f.requests {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

// RequestsByMethod returns the recorded requests with the given HTTP method.
func (f *FakeCompute) RequestsByMethod(method string) []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Request
	for _, r := range f.requests {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

func (f *FakeCompute) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	f.mu.Lock()
	f.requests = append(f.requests, Request{Method: r.Method, Path: r.URL.Path, Body: string(body)})
	resp, ok := f.routes[r.Method+" "+r.URL.Path]
	f.mu.Unlock()

	if !ok {
		resp = response{status: http.StatusNotFound, body: []byte(`{"error":{"code":404,"message":"not found"}}`)}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.status)
	_, _ = w.Write(resp.body)
}

// ClientSet returns a ClientSet whose clients all talk to the fake server.
func (f *FakeCompute) ClientSet(ctx context.Context) (*gcpUtils.ClientSet, error) {
	opts := []option.ClientOption{
		option.WithEndpoint(f.server.URL),
		option.WithoutAuthentication(),
		option.WithHTTPClient(f.server.Client()),
	}
	cs := &gcpUtils.ClientSet{}
	var errs []error
	var err error
	if cs.Instances, err = compute.NewInstancesRESTClient(ctx, opts...); err != nil {
		errs = append(errs, err)
	}
	if cs.Regions, err = compute.NewRegionsRESTClient(ctx, opts...); err != nil {
		errs = append(errs, err)
	}
	if cs.ZoneOperations, err = compute.NewZoneOperationsRESTClient(ctx, opts...); err != nil {
		errs = append(errs, err)
	}
	if cs.InstanceGroupManagers, err = compute.NewInstanceGroupManagersRESTClient(ctx, opts...); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return nil, errors.Join(append(errs, cs.Close())...)
	}
	return cs, nil
}
