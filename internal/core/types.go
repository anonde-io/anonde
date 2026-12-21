// Package core owns anonde server's business logic: the Service type
// that orchestrates analyze → tokenize → vault → reveal, the internal
// request/response DTOs the transport layers convert proto messages
// to/from, and the Vault/Store/PolicyAuthorizer interfaces that wire
// in pluggable storage and authz backends.
//
// core has no dependency on the api layer (Connect, gRPC, gateway,
// HTTP server) and no dependency on a specific Store/Vault impl. The
// store package depends on core for the interface definitions and
// shared data types; the api package depends on core for Service and
// the DTOs. cmd/anonde wires them all together.
package core

import "github.com/anonde-io/anonde/analyzer"

// IngestRequest creates a new anonymization. ID is optional; if
// empty, the service mints one (prefixed `anon_`) and returns it in
// IngestResponse.
type IngestRequest struct {
	TenantID      string `json:"tenant_id"`
	ID            string `json:"id,omitempty"`
	Content       string `json:"content"`
	ContentFormat string `json:"content_format,omitempty"`

	// Optional analyzer overrides. Empty/zero means use service defaults.
	Language       string   `json:"language,omitempty"`
	Entities       []string `json:"entities,omitempty"`
	ScoreThreshold float64  `json:"score_threshold,omitempty"`
	DisableNER     bool     `json:"disable_ner,omitempty"`
	// AllowList / DenyList map onto analyzer.AnalysisConfig.AllowList /
	// DenyList. Capped at MaxListEntries entries of MaxListTermBytes
	// bytes each.
	AllowList []string `json:"allow_list,omitempty"`
	DenyList  []string `json:"deny_list,omitempty"`
}

type IngestResponse struct {
	TenantID           string                      `json:"tenant_id"`
	ID                 string                      `json:"id"`
	AnonymizedContent  string                      `json:"anonymized_content"`
	DetectedEntitySize int                         `json:"detected_entity_size"`
	Findings           []analyzer.RecognizerResult `json:"findings"`
	Tokens             []TokenRef                  `json:"tokens"`
}

type TokenRef struct {
	Token      string `json:"token"`
	EntityType string `json:"entity_type"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
}

// StoreRecord is the persisted anonymization: the anonymized blob plus
// the token offsets needed to reveal it. For binary formats (PDF) the
// OriginalBytes and AnonymizedBytes fields hold the round-trippable
// data; AnonymizedContent stays empty in that case. JSON encoding of
// the byte fields uses base64; fine for the bbolt backend, cheap
// in-memory.
type StoreRecord struct {
	TenantID          string     `json:"tenant_id"`
	ID                string     `json:"id"`
	ContentFormat     string     `json:"content_format,omitempty"`
	AnonymizedContent string     `json:"anonymized_content"`
	Tokens            []TokenRef `json:"tokens"`

	// OriginalBytes is populated for binary formats so reveal can
	// return the exact pre-anonymisation artefact (e.g. the original
	// PDF). Empty for text/json/ndjson/logs paths where reveal
	// reconstructs from tokens.
	OriginalBytes []byte `json:"original_bytes,omitempty"`
	// AnonymizedBytes is the post-redaction binary artefact for the
	// same. Returned by Ingest as the response body for binary
	// formats; cached here so subsequent calls don't have to
	// re-render.
	AnonymizedBytes []byte `json:"anonymized_bytes,omitempty"`
}

// VaultEntry stores one token mapping.
type VaultEntry struct {
	Token      string
	EntityType string
	Cleartext  string
}

type DetokenizeRequest struct {
	TenantID string   `json:"tenant_id"`
	ID       string   `json:"id"`
	Actor    string   `json:"actor"`
	Purpose  string   `json:"purpose"`
	Tokens   []string `json:"tokens"`
}

type DetokenizeResponse struct {
	TenantID string            `json:"tenant_id"`
	ID       string            `json:"id"`
	Resolved map[string]string `json:"resolved"`
}

type RevealRequest struct {
	TenantID      string `json:"tenant_id"`
	ID            string `json:"id"`
	Actor         string `json:"actor"`
	Purpose       string `json:"purpose"`
	Content       string `json:"content"`
	ContentFormat string `json:"content_format,omitempty"`
}

type RevealResponse struct {
	TenantID            string            `json:"tenant_id"`
	ID                  string            `json:"id"`
	DeanonymizedContent string            `json:"deanonymized_content"`
	Resolved            map[string]string `json:"resolved"`
}

type SynthesizeRequest struct {
	Content        string   `json:"content"`
	ContentFormat  string   `json:"content_format,omitempty"`
	Language       string   `json:"language,omitempty"`
	Entities       []string `json:"entities,omitempty"`
	ScoreThreshold float64  `json:"score_threshold,omitempty"`
	DisableNER     bool     `json:"disable_ner,omitempty"`
	// AllowList / DenyList: same as IngestRequest.
	AllowList []string `json:"allow_list,omitempty"`
	DenyList  []string `json:"deny_list,omitempty"`
	// Consistent=true means the same input text always produces the same fake.
	Consistent bool `json:"consistent,omitempty"`
	// DocScoped=true (requires Consistent) means the same text maps to the same
	// fake within this single request only.
	DocScoped bool `json:"doc_scoped,omitempty"`
}

type SynthesizeResponse struct {
	Content  string                      `json:"content"`
	Findings []analyzer.RecognizerResult `json:"findings"`
}

// AnalyzeRequest is a detection-only request: Service.Analyze returns
// findings and never touches the vault or the store. ContentFormat is
// text | json | ndjson | logs | auto (empty = text); pdf is rejected.
type AnalyzeRequest struct {
	Content        string   `json:"content"`
	ContentFormat  string   `json:"content_format,omitempty"`
	Language       string   `json:"language,omitempty"`
	Entities       []string `json:"entities,omitempty"`
	ScoreThreshold float64  `json:"score_threshold,omitempty"`
	DisableNER     bool     `json:"disable_ner,omitempty"`
	AllowList      []string `json:"allow_list,omitempty"`
	DenyList       []string `json:"deny_list,omitempty"`
}

// AnalyzeResponse carries the findings (document-relative byte offsets,
// adjacent same-type spans merged as Ingest merges them) plus the
// language and content format the request was resolved to.
type AnalyzeResponse struct {
	Findings      []analyzer.RecognizerResult `json:"findings"`
	Language      string                      `json:"language"`
	ContentFormat string                      `json:"content_format"`
}

// EntityInfo is one detectable entity type and the names of the
// recognizers that can emit it (sorted, de-duplicated).
type EntityInfo struct {
	EntityType  string   `json:"entity_type"`
	Recognizers []string `json:"recognizers"`
}

// RecognizerInfo is one registered recognizer. Recognizers registered
// more than once under the same name are folded into one entry whose
// entity and language sets are the union of every registration.
type RecognizerInfo struct {
	Name               string   `json:"name"`
	SupportedEntities  []string `json:"supported_entities"`
	SupportedLanguages []string `json:"supported_languages"`
}

// EntityCatalog is what Service.ListEntities returns: the live
// registry seen two ways, by entity type and by recognizer.
type EntityCatalog struct {
	Entities    []EntityInfo     `json:"entities"`
	Recognizers []RecognizerInfo `json:"recognizers"`
}

// VersionInfo is populated by the binary entrypoint (cmd/anonde) and
// served back by GetVersion. The service layer doesn't introspect the
// analyzer because the backend selection lives at main wiring time.
type VersionInfo struct {
	AnalyzerBackend string
	Model           string
	BuildSHA        string
	GoVersion       string
	APIVersion      string
}

// DeleteResult reports what DeleteAnonymization actually did. The RPC
// itself is idempotent OK, but callers may want to distinguish
// "nothing was here" from "we cleaned up N tokens" for metrics / audit
// purposes.
type DeleteResult struct {
	Deleted       bool
	TokensDeleted int
}
