package bridge

import (
	"context"
	"errors"

	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
)

// maxSequence is the longest sequence the UI may send (the aligner's cell limit refuses big pairs anyway).
const maxSequence = 200_000

// AlignResult matches the TypeScript AlignResult; a cancelled alignment has reason "cancelled".
type AlignResult struct {
	OK        bool           `json:"ok"`
	Alignment *bio.Alignment `json:"alignment,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// Align aligns two protein sequences (global, BLOSUM62, gaps -11/-1). jobID lets the UI cancel it
// with AlignCancel; progress is sent to the UI as "align:progress" events.
func (b *Bridge) Align(jobID, seqA, seqB string) AlignResult {
	if !checkRequestID(jobID) || len(seqA) > maxSequence || len(seqB) > maxSequence {
		return AlignResult{Reason: string(bio.BadCharacter), Message: "Malformed alignment request."}
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	if b.jobs == nil {
		b.jobs = map[string]context.CancelFunc{}
	}
	if old, ok := b.jobs[jobID]; ok {
		old()
	}
	b.jobs[jobID] = cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.jobs, jobID)
		b.mu.Unlock()
		cancel()
	}()

	o := bio.DefaultAlignOptions
	o.Progress = func(f float64) { b.desktop.Progress(jobID, f) }
	aln, err := bio.AlignGlobal(ctx, seqA, seqB, o)
	if err != nil {
		var ae *bio.AlignError
		if errors.As(err, &ae) {
			return AlignResult{Reason: string(ae.Reason), Message: ae.Message}
		}
		return AlignResult{Reason: string(bio.TooLarge), Message: "The alignment failed to run."}
	}
	return AlignResult{OK: true, Alignment: &aln}
}

// AlignCancel stops a running alignment.
func (b *Bridge) AlignCancel(jobID string) {
	b.mu.Lock()
	cancel, ok := b.jobs[jobID]
	b.mu.Unlock()
	if ok {
		cancel()
	}
}
