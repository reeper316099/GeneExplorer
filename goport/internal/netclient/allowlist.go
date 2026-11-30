package netclient

import "time"

// HostPolicy is the per-host limit set. Every limit is deliberately below the source's published or
// observed limit (see docs/PHASE1-REPORT.md in the Electron app).
type HostPolicy struct {
	RatePerSec    float64       // sustained requests per second (token refill rate)
	Burst         float64       // bucket capacity
	MaxJSONBytes  int64         // cap on a JSON/text response
	MaxFileBytes  int64         // cap on a structure-file response
	TTL           time.Duration // default cache lifetime
	MaxConcurrent int           // simultaneous requests to this host
}

const day = 24 * time.Hour

// APIHosts are the only hosts the network client may call.
var APIHosts = map[string]HostPolicy{
	// UniProt: no published numeric limit found; be conservative.
	"rest.uniprot.org": {RatePerSec: 5, Burst: 5, MaxJSONBytes: 25_000_000, MaxFileBytes: 25_000_000, TTL: 7 * day, MaxConcurrent: 4},
	// NCBI Datasets: 5 req/s without a key (x-ratelimit-limit header observed), so use 3.
	"api.ncbi.nlm.nih.gov": {RatePerSec: 3, Burst: 3, MaxJSONBytes: 25_000_000, MaxFileBytes: 25_000_000, TTL: 7 * day, MaxConcurrent: 3},
	// Ensembl publishes ~15 req/s and 55,000/hour; use 8/s.
	"rest.ensembl.org": {RatePerSec: 8, Burst: 8, MaxJSONBytes: 25_000_000, MaxFileBytes: 25_000_000, TTL: 7 * day, MaxConcurrent: 4},
	// AlphaFold: needs a User-Agent; structure files come from the same host.
	"alphafold.ebi.ac.uk": {RatePerSec: 5, Burst: 5, MaxJSONBytes: 25_000_000, MaxFileBytes: 50_000_000, TTL: 30 * day, MaxConcurrent: 4},
	// OrthoDB: some calls take ~5 s and payloads reach 7 MB; stay gentle.
	"data.orthodb.org": {RatePerSec: 2, Burst: 2, MaxJSONBytes: 25_000_000, MaxFileBytes: 25_000_000, TTL: 14 * day, MaxConcurrent: 2},
}

// ExternalHosts are the hosts that may be opened in the system browser (https only).
var ExternalHosts = map[string]bool{
	"www.ncbi.nlm.nih.gov": true, "www.uniprot.org": true, "rest.uniprot.org": true,
	"alphafold.ebi.ac.uk": true, "www.ensembl.org": true, "www.orthodb.org": true, "github.com": true,
	"creativecommons.org": true, "www.clinicalgenome.org": true, "gnomad.broadinstitute.org": true,
	"doi.org": true,
}

// allowedHeaders are the request headers the UI may set; everything else is dropped. The User-Agent
// is always set by the client itself.
var allowedHeaders = map[string]bool{"accept": true, "content-type": true}
