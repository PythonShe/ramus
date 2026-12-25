package ui

import (
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"ramus/internal/drafts"
)

// UnsentReviews are the comments written in the tabs' pull request
// reviews and not sent, for the system ending the session, which no
// question can hold: opening each pull request again gives them back. One
// being sent may have reached the host, and is among them.
func (a *App) UnsentReviews() []drafts.Review {
	var out []drafts.Review
	for _, t := range a.tabs {
		if rv := t.pr.rv; rv != nil {
			if r := rv.written(); !r.Empty() {
				out = append(out, r)
			}
		}
	}
	return out
}

// written is what the review holds that was not sent.
func (rv *prReview) written() drafts.Review {
	r := drafts.Review{Repo: rv.repo, N: rv.n, Drafts: slices.Clone(rv.drafts), At: rv.draftsAt, Summary: rv.unsentSummary(), Comment: rv.comment}
	if cp := rv.compose; cp != nil && strings.TrimSpace(cp.body) != "" {
		r.Compose = &drafts.Compose{Draft: cp.draft(cp.body), OID: hex.EncodeToString([]byte(cp.oid)), At: cp.at}
	}
	for id, s := range rv.replies {
		if s != nil && strings.TrimSpace(*s) != "" {
			if r.Replies == nil {
				r.Replies = map[string]string{}
			}
			r.Replies[id] = *s
		}
	}
	return r
}

// restore gives the review back what was written in it.
func (rv *prReview) restore(r drafts.Review) {
	rv.drafts, rv.draftsAt, rv.summary, rv.comment = r.Drafts, r.At, r.Summary, r.Comment
	if c := r.Compose; c != nil {
		d := c.Draft
		// An id that does not read is no commit's: the comment then shows
		// as written on older commits.
		oid, _ := hex.DecodeString(c.OID)
		rv.compose = &prCompose{path: d.Path, oldPath: d.OldPath, side: d.Side, start: d.StartLine, line: d.Line, across: d.Across,
			body: d.Body, oid: string(oid), at: c.At}
	}
	for id, s := range maps.All(r.Replies) {
		rv.replies[id] = &s
	}
}
