package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/anonde-io/anonde"
	anondev1 "github.com/anonde-io/anonde/gen/anonde/v1"
	"github.com/anonde-io/anonde/gen/anonde/v1/anondev1connect"
	"github.com/anonde-io/anonde/internal/content"
	"github.com/anonde-io/anonde/internal/core"
	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/store"
)

// Cross-transport tests for the analyze / list-entities RPCs and the
// allow_list / deny_list fields. One server (HTTP/1.1 + h2c on one port,
// as in production) is driven through all three surfaces: REST via the
// grpc-gateway, Connect, and native gRPC (grpc-go over h2c). Each case
// runs once per transport so a field that is wired on one surface but not
// another fails here.

// countingVault / countingStore wrap the in-memory backends and count
// every call, so tests can prove a path never touched them.
type countingVault struct {
	core.Vault
	calls atomic.Int64
}

func (v *countingVault) Put(ctx context.Context, tenantID string, e core.VaultEntry) error {
	v.calls.Add(1)
	return v.Vault.Put(ctx, tenantID, e)
}

func (v *countingVault) Get(ctx context.Context, tenantID, token string) (core.VaultEntry, error) {
	v.calls.Add(1)
	return v.Vault.Get(ctx, tenantID, token)
}

func (v *countingVault) Delete(ctx context.Context, tenantID, token string) error {
	v.calls.Add(1)
	return v.Vault.Delete(ctx, tenantID, token)
}

type countingStore struct {
	core.Store
	calls atomic.Int64
}

func (s *countingStore) Put(ctx context.Context, r core.StoreRecord) error {
	s.calls.Add(1)
	return s.Store.Put(ctx, r)
}

func (s *countingStore) Get(ctx context.Context, tenantID, id string) (core.StoreRecord, error) {
	s.calls.Add(1)
	return s.Store.Get(ctx, tenantID, id)
}

func (s *countingStore) Delete(ctx context.Context, tenantID, id string) (bool, error) {
	s.calls.Add(1)
	return s.Store.Delete(ctx, tenantID, id)
}

// transport is the slice of the Service API these tests drive, with the
// error reduced to a transport-neutral code ("ok", "invalid_argument", …).
type transport interface {
	name() string
	analyze(*anondev1.AnalyzeContentRequest) (*anondev1.AnalyzeContentResponse, string)
	listEntities(*anondev1.ListEntitiesRequest) (*anondev1.ListEntitiesResponse, string)
	create(*anondev1.CreateAnonymizationRequest) (*anondev1.CreateAnonymizationResponse, string)
	synthesize(*anondev1.SynthesizeContentRequest) (*anondev1.SynthesizeContentResponse, string)
	anonymizePDF(*anondev1.AnonymizePDFRequest) string
}

type transportEnv struct {
	vault      *countingVault
	store      *countingStore
	redactor   *stubRedactor
	transports []transport
}

func newTransportEnv(t *testing.T) *transportEnv {
	t.Helper()
	env := &transportEnv{
		vault:    &countingVault{Vault: store.NewMemoryVault()},
		store:    &countingStore{Store: store.NewMemoryStore()},
		redactor: &stubRedactor{},
	}
	svc := core.NewService(
		anonde.DefaultAnalyzerEngine(),
		anonde.DefaultAnonymizerEngine(),
		env.vault,
		env.store,
		allowAllPolicy{},
		metrics.NewNoop(),
	)
	svc.SetPDFRedactor(env.redactor)

	srv := httptest.NewUnstartedServer(NewHTTPServer(svc).Routes())
	srv.Config.Protocols = NewServerProtocols()
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := grpc.NewClient(strings.TrimPrefix(srv.URL, "http://"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	env.transports = []transport{
		restTransport{t: t, srv: srv},
		connectTransport{c: anondev1connect.NewServiceClient(srv.Client(), srv.URL)},
		grpcTransport{c: anondev1.NewServiceClient(conn)},
	}
	return env
}

// --- REST (grpc-gateway) ---------------------------------------------

type restTransport struct {
	t   *testing.T
	srv *httptest.Server
}

func (restTransport) name() string { return "rest" }

// call sends msg as snake_case JSON (the documented wire shape) and
// decodes a 200 body into out. Non-200 statuses map to a code.
func (r restTransport) call(method, path string, msg, out proto.Message) string {
	r.t.Helper()
	var body io.Reader
	if msg != nil {
		raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(msg)
		if err != nil {
			r.t.Fatalf("marshal: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, r.srv.URL+path, body)
	if err != nil {
		r.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return httpStatusCode(resp.StatusCode)
	}
	if err := protojson.Unmarshal(raw, out); err != nil {
		r.t.Fatalf("decode %s: %v (%s)", path, err, raw)
	}
	return "ok"
}

func httpStatusCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_argument"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusInternalServerError:
		return "internal"
	default:
		return fmt.Sprintf("http_%d", status)
	}
}

func (r restTransport) analyze(m *anondev1.AnalyzeContentRequest) (*anondev1.AnalyzeContentResponse, string) {
	out := &anondev1.AnalyzeContentResponse{}
	return out, r.call(http.MethodPost, "/v1/analyses", m, out)
}

func (r restTransport) listEntities(m *anondev1.ListEntitiesRequest) (*anondev1.ListEntitiesResponse, string) {
	out := &anondev1.ListEntitiesResponse{}
	path := "/v1/entities"
	if m.GetLanguage() != "" {
		path += "?language=" + url.QueryEscape(m.GetLanguage())
	}
	return out, r.call(http.MethodGet, path, nil, out)
}

func (r restTransport) create(m *anondev1.CreateAnonymizationRequest) (*anondev1.CreateAnonymizationResponse, string) {
	out := &anondev1.CreateAnonymizationResponse{}
	return out, r.call(http.MethodPost, "/v1/anonymizations", m, out)
}

func (r restTransport) synthesize(m *anondev1.SynthesizeContentRequest) (*anondev1.SynthesizeContentResponse, string) {
	out := &anondev1.SynthesizeContentResponse{}
	return out, r.call(http.MethodPost, "/v1/synthesize", m, out)
}

// anonymizePDF sends the raw PDF body and binds the lists as repeated
// query parameters, the documented REST shape.
func (r restTransport) anonymizePDF(m *anondev1.AnonymizePDFRequest) string {
	r.t.Helper()
	q := url.Values{}
	q.Set("tenant_id", m.GetTenantId())
	for _, v := range m.GetAllowList() {
		q.Add("allow_list", v)
	}
	for _, v := range m.GetDenyList() {
		q.Add("deny_list", v)
	}
	req, err := http.NewRequest(http.MethodPost, r.srv.URL+"/v1/anonymizations/pdf?"+q.Encode(), bytes.NewReader(m.GetPdfContent()))
	if err != nil {
		r.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mimeApplicationPDF)
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return httpStatusCode(resp.StatusCode)
	}
	return "ok"
}

// --- Connect -----------------------------------------------------------

type connectTransport struct {
	c anondev1connect.ServiceClient
}

func (connectTransport) name() string { return "connect" }

func connectCode(err error) string {
	if err == nil {
		return "ok"
	}
	return connect.CodeOf(err).String()
}

func (c connectTransport) analyze(m *anondev1.AnalyzeContentRequest) (*anondev1.AnalyzeContentResponse, string) {
	resp, err := c.c.AnalyzeContent(context.Background(), connect.NewRequest(m))
	if err != nil {
		return nil, connectCode(err)
	}
	return resp.Msg, "ok"
}

func (c connectTransport) listEntities(m *anondev1.ListEntitiesRequest) (*anondev1.ListEntitiesResponse, string) {
	resp, err := c.c.ListEntities(context.Background(), connect.NewRequest(m))
	if err != nil {
		return nil, connectCode(err)
	}
	return resp.Msg, "ok"
}

func (c connectTransport) create(m *anondev1.CreateAnonymizationRequest) (*anondev1.CreateAnonymizationResponse, string) {
	resp, err := c.c.CreateAnonymization(context.Background(), connect.NewRequest(m))
	if err != nil {
		return nil, connectCode(err)
	}
	return resp.Msg, "ok"
}

func (c connectTransport) synthesize(m *anondev1.SynthesizeContentRequest) (*anondev1.SynthesizeContentResponse, string) {
	resp, err := c.c.SynthesizeContent(context.Background(), connect.NewRequest(m))
	if err != nil {
		return nil, connectCode(err)
	}
	return resp.Msg, "ok"
}

func (c connectTransport) anonymizePDF(m *anondev1.AnonymizePDFRequest) string {
	_, err := c.c.AnonymizePDF(context.Background(), connect.NewRequest(m))
	return connectCode(err)
}

// --- native gRPC -------------------------------------------------------

type grpcTransport struct {
	c anondev1.ServiceClient
}

func (grpcTransport) name() string { return "grpc" }

// grpcCode renders a gRPC status code in Connect's snake_case spelling
// so all three transports compare against the same strings.
func grpcCode(err error) string {
	if err == nil {
		return "ok"
	}
	return connect.Code(status.Code(err)).String()
}

func (g grpcTransport) analyze(m *anondev1.AnalyzeContentRequest) (*anondev1.AnalyzeContentResponse, string) {
	resp, err := g.c.AnalyzeContent(context.Background(), m)
	return resp, grpcCode(err)
}

func (g grpcTransport) listEntities(m *anondev1.ListEntitiesRequest) (*anondev1.ListEntitiesResponse, string) {
	resp, err := g.c.ListEntities(context.Background(), m)
	return resp, grpcCode(err)
}

func (g grpcTransport) create(m *anondev1.CreateAnonymizationRequest) (*anondev1.CreateAnonymizationResponse, string) {
	resp, err := g.c.CreateAnonymization(context.Background(), m)
	return resp, grpcCode(err)
}

func (g grpcTransport) synthesize(m *anondev1.SynthesizeContentRequest) (*anondev1.SynthesizeContentResponse, string) {
	resp, err := g.c.SynthesizeContent(context.Background(), m)
	return resp, grpcCode(err)
}

func (g grpcTransport) anonymizePDF(m *anondev1.AnonymizePDFRequest) string {
	_, err := g.c.AnonymizePDF(context.Background(), m)
	return grpcCode(err)
}

// --- tests ---------------------------------------------------------------

const listsDoc = "Write to fixture@example.com and bob@example.com about Projekt STARFLEET."

func listsOptions() *anondev1.AnalyzerOptions {
	return &anondev1.AnalyzerOptions{
		Language:  "en",
		AllowList: []string{"fixture@example.com"},
		DenyList:  []string{"starfleet"},
	}
}

func findingTexts(doc string, fs []*anondev1.Finding) map[string]string {
	out := map[string]string{}
	for _, f := range fs {
		out[doc[f.GetStart():f.GetEnd()]] = f.GetEntityType()
	}
	return out
}

func TestAnalyzeContent_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	for _, tr := range env.transports {
		resp, code := tr.analyze(&anondev1.AnalyzeContentRequest{
			Content: listsDoc,
			Options: listsOptions(),
		})
		if code != "ok" {
			t.Fatalf("%s: AnalyzeContent code %s", tr.name(), code)
		}
		got := findingTexts(listsDoc, resp.GetFindings())
		want := map[string]string{"bob@example.com": "EMAIL_ADDRESS", "STARFLEET": "DENY_LIST"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: findings = %v, want %v", tr.name(), got, want)
		}
		for _, f := range resp.GetFindings() {
			if f.GetEntityType() == "DENY_LIST" && (f.GetScore() != 1.0 || f.GetRecognizerName() != "DenyListScanner") {
				t.Fatalf("%s: DENY_LIST finding = %+v", tr.name(), f)
			}
		}
		if resp.GetLanguage() != "en" || resp.GetContentFormat() != "text" {
			t.Fatalf("%s: language/content_format = %q/%q", tr.name(), resp.GetLanguage(), resp.GetContentFormat())
		}

		auto, code := tr.analyze(&anondev1.AnalyzeContentRequest{
			Content:       `{"to":"bob@example.com"}`,
			ContentFormat: "auto",
			Options:       &anondev1.AnalyzerOptions{Language: "en"},
		})
		if code != "ok" || auto.GetContentFormat() != "json" || len(auto.GetFindings()) != 1 {
			t.Fatalf("%s: auto json analyze = %v / %s", tr.name(), auto, code)
		}
	}
	if n := env.vault.calls.Load(); n != 0 {
		t.Fatalf("AnalyzeContent made %d vault calls, want 0", n)
	}
	if n := env.store.calls.Load(); n != 0 {
		t.Fatalf("AnalyzeContent made %d store calls, want 0", n)
	}
}

func TestAnalyzeContent_RejectsBadInput_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	tooMany := make([]string, core.MaxListEntries+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("t%d", i)
	}
	cases := map[string]*anondev1.AnalyzeContentRequest{
		"empty content":  {},
		"pdf format":     {Content: "JVBERi0=", ContentFormat: "pdf"},
		"allow too many": {Content: "x", Options: &anondev1.AnalyzerOptions{AllowList: tooMany}},
		"deny too long":  {Content: "x", Options: &anondev1.AnalyzerOptions{DenyList: []string{strings.Repeat("x", core.MaxListTermBytes+1)}}},
		"deny hit cap":   {Content: strings.Repeat("a ", content.MaxDenyListHits+1), Options: &anondev1.AnalyzerOptions{DenyList: []string{"a"}}},
		"zero threshold": {Content: "x", Options: &anondev1.AnalyzerOptions{ScoreThresholdSet: true}},
	}
	for _, tr := range env.transports {
		for name, req := range cases {
			if _, code := tr.analyze(req); code != "invalid_argument" {
				t.Fatalf("%s/%s: code %s, want invalid_argument", tr.name(), name, code)
			}
		}
	}
}

// TestAnalyzeContent_OptionsReachAnalyzer_AllTransports: entities and
// score_threshold are honoured on the new RPC, and deny hits (score 1.0)
// are kept regardless of both.
func TestAnalyzeContent_OptionsReachAnalyzer_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	const doc = "Mail bob@example.com, IBAN DE89 3704 0044 0532 0130 00, Projekt STARFLEET"
	for _, tr := range env.transports {
		resp, code := tr.analyze(&anondev1.AnalyzeContentRequest{
			Content: doc,
			Options: &anondev1.AnalyzerOptions{Language: "en", Entities: []string{"EMAIL_ADDRESS"}, DenyList: []string{"starfleet"}},
		})
		if code != "ok" {
			t.Fatalf("%s: code %s", tr.name(), code)
		}
		got := findingTexts(doc, resp.GetFindings())
		want := map[string]string{"bob@example.com": "EMAIL_ADDRESS", "STARFLEET": "DENY_LIST"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: entities filter: findings = %v, want %v", tr.name(), got, want)
		}

		resp, code = tr.analyze(&anondev1.AnalyzeContentRequest{
			Content: doc,
			Options: &anondev1.AnalyzerOptions{Language: "en", ScoreThreshold: 0.9999, ScoreThresholdSet: true, DenyList: []string{"starfleet"}},
		})
		if code != "ok" {
			t.Fatalf("%s: code %s", tr.name(), code)
		}
		for _, f := range resp.GetFindings() {
			if f.GetScore() < 0.9999 {
				t.Fatalf("%s: score_threshold ignored: %+v", tr.name(), f)
			}
		}
		if findingTexts(doc, resp.GetFindings())["STARFLEET"] != "DENY_LIST" {
			t.Fatalf("%s: deny hit dropped by score_threshold: %+v", tr.name(), resp.GetFindings())
		}
	}
}

// TestDenyList_NeverShrinksCoverage_AllTransports: a deny term inside a
// PERSON / URL / postal-code span must not evict that span (it used to:
// the score-1.0 hit beat the wider finding in conflict resolution).
func TestDenyList_NeverShrinksCoverage_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	const doc = "Herr Thomas Becker, Hauptstraße 12, 10115 Berlin, https://intranet.example.org/u/tbecker"
	opts := func(deny ...string) *anondev1.AnalyzerOptions {
		return &anondev1.AnalyzerOptions{Language: "de", DenyList: deny}
	}
	covered := func(fs []*anondev1.Finding) map[int32]bool {
		out := map[int32]bool{}
		for _, f := range fs {
			for i := f.GetStart(); i < f.GetEnd(); i++ {
				out[i] = true
			}
		}
		return out
	}
	for _, tr := range env.transports {
		base, code := tr.analyze(&anondev1.AnalyzeContentRequest{Content: doc, Options: opts()})
		if code != "ok" || len(base.GetFindings()) < 3 {
			t.Fatalf("%s: baseline %v / %s", tr.name(), base.GetFindings(), code)
		}
		baseCov := covered(base.GetFindings())
		for _, term := range []string{"Becker", "Berlin", "example.org", "Hauptstraße"} {
			an, code := tr.analyze(&anondev1.AnalyzeContentRequest{Content: doc, Options: opts(term)})
			if code != "ok" {
				t.Fatalf("%s %q: code %s", tr.name(), term, code)
			}
			cov := covered(an.GetFindings())
			for i := range baseCov {
				if !cov[i] {
					t.Fatalf("%s: deny %q lost coverage at byte %d: %v", tr.name(), term, i, an.GetFindings())
				}
			}
			created, code := tr.create(&anondev1.CreateAnonymizationRequest{TenantId: "acme", Content: doc, Options: opts(term)})
			if code != "ok" {
				t.Fatalf("%s %q: create code %s", tr.name(), term, code)
			}
			for _, f := range base.GetFindings() {
				if surface := doc[f.GetStart():f.GetEnd()]; strings.Contains(created.GetAnonymizedContent(), surface) {
					t.Fatalf("%s: deny %q leaked %s %q: %q", tr.name(), term, f.GetEntityType(), surface, created.GetAnonymizedContent())
				}
			}
			synth, code := tr.synthesize(&anondev1.SynthesizeContentRequest{Content: doc, Options: opts(term)})
			if code != "ok" {
				t.Fatalf("%s %q: synthesize code %s", tr.name(), term, code)
			}
			for _, f := range base.GetFindings() {
				if surface := doc[f.GetStart():f.GetEnd()]; strings.Contains(synth.GetContent(), surface) {
					t.Fatalf("%s: synthesize with deny %q leaked %s %q: %q", tr.name(), term, f.GetEntityType(), surface, synth.GetContent())
				}
			}
		}
	}
}

func TestListEntities_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	reg := anonde.DefaultAnalyzerEngine().Registry
	for _, tr := range env.transports {
		for _, lang := range []string{"", "de"} {
			resp, code := tr.listEntities(&anondev1.ListEntitiesRequest{Language: lang})
			if code != "ok" {
				t.Fatalf("%s(%q): code %s", tr.name(), lang, code)
			}
			listed := map[string]map[string]bool{}
			for _, e := range resp.GetEntities() {
				listed[e.GetEntityType()] = map[string]bool{}
				for _, r := range e.GetRecognizers() {
					listed[e.GetEntityType()][r] = true
				}
			}
			recs := reg.All()
			if lang != "" {
				recs = reg.GetByLanguage(lang)
			}
			for _, rec := range recs {
				for _, et := range rec.SupportedEntities() {
					if !listed[et][rec.Name()] {
						t.Fatalf("%s(%q): %s from %s not listed", tr.name(), lang, et, rec.Name())
					}
				}
			}
			if len(resp.GetRecognizers()) == 0 || len(listed) == 0 {
				t.Fatalf("%s(%q): empty catalog", tr.name(), lang)
			}
		}
	}
}

func TestCreateAnonymization_AllowDenyLists_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	for _, tr := range env.transports {
		resp, code := tr.create(&anondev1.CreateAnonymizationRequest{
			TenantId: "acme",
			Content:  listsDoc,
			Options:  listsOptions(),
		})
		if code != "ok" {
			t.Fatalf("%s: create code %s", tr.name(), code)
		}
		out := resp.GetAnonymizedContent()
		if !strings.Contains(out, "fixture@example.com") || strings.Contains(out, "bob@example.com") ||
			strings.Contains(out, "STARFLEET") || !strings.Contains(out, "<DENY_LIST_") {
			t.Fatalf("%s: anonymized = %q", tr.name(), out)
		}

		_, code = tr.create(&anondev1.CreateAnonymizationRequest{
			TenantId: "acme",
			Content:  listsDoc,
			Options:  &anondev1.AnalyzerOptions{AllowList: make([]string, core.MaxListEntries+1)},
		})
		if code != "invalid_argument" {
			t.Fatalf("%s: oversize allow_list code %s, want invalid_argument", tr.name(), code)
		}
	}
}

func TestSynthesizeContent_AllowDenyLists_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	for _, tr := range env.transports {
		resp, code := tr.synthesize(&anondev1.SynthesizeContentRequest{
			Content: listsDoc,
			Options: listsOptions(),
		})
		if code != "ok" {
			t.Fatalf("%s: synthesize code %s", tr.name(), code)
		}
		out := resp.GetContent()
		if !strings.Contains(out, "fixture@example.com") || strings.Contains(out, "bob@example.com") || strings.Contains(out, "STARFLEET") {
			t.Fatalf("%s: synthesized = %q", tr.name(), out)
		}

		_, code = tr.synthesize(&anondev1.SynthesizeContentRequest{
			Content: listsDoc,
			Options: &anondev1.AnalyzerOptions{DenyList: []string{strings.Repeat("y", core.MaxListTermBytes+1)}},
		})
		if code != "invalid_argument" {
			t.Fatalf("%s: oversize deny_list code %s, want invalid_argument", tr.name(), code)
		}
	}
}

func TestAnonymizePDF_AllowDenyLists_AllTransports(t *testing.T) {
	env := newTransportEnv(t)
	for _, tr := range env.transports {
		env.redactor.lastOpts = nil
		code := tr.anonymizePDF(&anondev1.AnonymizePDFRequest{
			TenantId:   "acme",
			PdfContent: []byte("%PDF-1.4\nbody"),
			AllowList:  []string{"ACME GmbH", "fixture@example.com"},
			DenyList:   []string{"STARFLEET"},
		})
		if code != "ok" {
			t.Fatalf("%s: pdf code %s", tr.name(), code)
		}
		got := env.redactor.lastOpts
		if got == nil {
			t.Fatalf("%s: redactor not called", tr.name())
		}
		if !reflect.DeepEqual(got.AllowList, []string{"ACME GmbH", "fixture@example.com"}) || !reflect.DeepEqual(got.DenyList, []string{"STARFLEET"}) {
			t.Fatalf("%s: redactor got allow=%v deny=%v", tr.name(), got.AllowList, got.DenyList)
		}

		env.redactor.lastOpts = nil
		code = tr.anonymizePDF(&anondev1.AnonymizePDFRequest{
			TenantId:   "acme",
			PdfContent: []byte("%PDF-1.4\nbody"),
			DenyList:   make([]string, core.MaxListEntries+1),
		})
		if code != "invalid_argument" {
			t.Fatalf("%s: oversize pdf deny_list code %s, want invalid_argument", tr.name(), code)
		}
		if env.redactor.lastOpts != nil {
			t.Fatalf("%s: redactor ran despite the oversize list", tr.name())
		}
	}
}

// TestREST_AnalyzeContent_WireShape pins the JSON contract a curl user
// sees: camelCase input is accepted, output keys are snake_case.
func TestREST_AnalyzeContent_WireShape(t *testing.T) {
	srv, _ := newRESTTestEnv(t)
	status, body := httpJSON(t, srv, http.MethodPost, "/v1/analyses", map[string]any{
		"content":       listsDoc,
		"contentFormat": "text",
		"options": map[string]any{
			"language":  "en",
			"allowList": []string{"fixture@example.com"},
			"denyList":  []string{"starfleet"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("POST /v1/analyses: %d %v", status, body)
	}
	if body["content_format"] != "text" || body["language"] != "en" {
		t.Fatalf("unexpected body: %v", body)
	}
	raw, _ := json.Marshal(body["findings"])
	if !strings.Contains(string(raw), `"entity_type":"DENY_LIST"`) || !strings.Contains(string(raw), `"recognizer_name":"DenyListScanner"`) {
		t.Fatalf("findings not snake_case or missing DENY_LIST: %s", raw)
	}
	if strings.Contains(string(raw), "fixture@") {
		t.Fatalf("findings leak cleartext: %s", raw)
	}

	status, ents := httpJSON(t, srv, http.MethodGet, "/v1/entities?language=en", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /v1/entities: %d %v", status, ents)
	}
	list, _ := ents["entities"].([]any)
	if len(list) == 0 {
		t.Fatalf("no entities: %v", ents)
	}
	first, _ := list[0].(map[string]any)
	if _, ok := first["entity_type"]; !ok {
		t.Fatalf("entity entry not snake_case: %v", first)
	}
}

func TestExecuteListEntities_NoAnalyzerIsInternal(t *testing.T) {
	svc := core.NewService(nil, nil, store.NewMemoryVault(), store.NewMemoryStore(), allowAllPolicy{}, metrics.NewNoop())
	_, err := NewGRPCServer(svc).ListEntities(context.Background(), &anondev1.ListEntitiesRequest{})
	if got := grpcCode(err); got != "internal" {
		t.Fatalf("gRPC code %s, want internal", got)
	}
	_, err = NewConnectServer(svc).ListEntities(context.Background(), connect.NewRequest(&anondev1.ListEntitiesRequest{}))
	var cerr *connect.Error
	if !errors.As(err, &cerr) || cerr.Code() != connect.CodeInternal {
		t.Fatalf("Connect err %v, want CodeInternal", err)
	}
}
