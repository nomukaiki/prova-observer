package api

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// StorageQuota is a team's storage limit, set by a distribution (ADR 0019).
type StorageQuota struct {
	// LimitBytes is the limit for the whole team; 0 means none.
	LimitBytes int64
	// Label names the limit, e.g. the plan's name.
	Label string
	// ManageURL is where an admin changes the limit; empty for none.
	ManageURL string
	// UsedBytes is what counts against the limit when it is shared beyond this team (for
	// example by every team of one account); 0 means the team's own storage.
	UsedBytes int64
	// Detail says in one line how the limit is made up and what it covers.
	Detail string
}

func amount(a store.Amount) *provav1.StorageAmount {
	return &provav1.StorageAmount{Bytes: a.Bytes, Items: a.Items}
}

func idOrEmpty(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

// GetUsage implements UsageService: storage, its history and proof activity, limited to
// the applications the caller may see.
func (s *Server) GetUsage(ctx context.Context, req *connect.Request[provav1.GetUsageRequest]) (*connect.Response[provav1.GetUsageResponse], error) {
	p := principal(ctx)
	days := int(req.Msg.GetDays())
	switch {
	case days == 0:
		days = 30
	case days < 7 || days > 400:
		return nil, invalid("days must be 7 to 400")
	}
	rd, err := s.reader(ctx)
	if err != nil {
		return nil, err
	}
	f := store.UsageFilter{Reader: rd}
	if ref := req.Msg.GetApplicationId(); ref != "" {
		id, err := parseID("application_id", ref)
		if err != nil {
			return nil, err
		}
		a, err := s.st.GetApp(ctx, p.OrgID, id.String(), viewer(p), rd)
		if err != nil {
			return nil, storeErr(err, "application")
		}
		f.AppID, f.AppName = a.ID, a.Name
	}

	st, err := s.st.Storage(ctx, p.OrgID, f)
	if err != nil {
		return nil, storeErr(err, "usage")
	}
	total, proofs := st.Total()
	out := &provav1.GetUsageResponse{Storage: amount(total), Proofs: proofs}
	for _, a := range st.ByApp {
		out.ByApplication = append(out.ByApplication, &provav1.ApplicationUsage{
			ApplicationId: idOrEmpty(a.ID), Name: a.Name, Storage: amount(a.Storage), Proofs: a.Proofs})
	}
	for _, k := range st.ByKind {
		out.ByKind = append(out.ByKind, &provav1.KindUsage{Kind: k.Name, Storage: amount(k.Storage)})
	}
	for _, r := range st.ByRepository {
		out.ByRepository = append(out.ByRepository, &provav1.RepositoryUsage{Repository: r.Name, Storage: amount(r.Storage)})
	}
	for _, a := range st.ByAge {
		out.ByAge = append(out.ByAge, &provav1.AgeUsage{MinDays: int32(a.MinDays), MaxDays: int32(a.MaxDays), Storage: amount(a.Storage)})
	}
	for _, l := range st.Largest {
		out.LargestProofs = append(out.LargestProofs, &provav1.ProofUsage{ProofId: l.ID.String(), Title: l.Title, Application: l.App, Storage: amount(l.Storage)})
	}

	now := time.Now().UTC()
	from := now.AddDate(0, 0, -(days - 1))
	hist, start, err := s.st.StorageHistory(ctx, p.OrgID, f, from, now.AddDate(0, 0, -1))
	if err != nil {
		return nil, storeErr(err, "usage")
	}
	for _, d := range hist {
		out.History = append(out.History, &provav1.StorageDay{Day: d.Day.Format(time.DateOnly), Storage: amount(d.Storage)})
	}
	// Today is live.
	out.History = append(out.History, &provav1.StorageDay{Day: now.Format(time.DateOnly), Storage: amount(total)})
	if !start.IsZero() {
		out.HistoryStart = start.Format(time.DateOnly)
	} else {
		out.HistoryStart = now.Format(time.DateOnly)
	}

	since := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	act, authors, apps, err := s.st.Activity(ctx, p.OrgID, f, since)
	if err != nil {
		return nil, storeErr(err, "usage")
	}
	byDay := map[string]store.ActivityDay{}
	for _, d := range act {
		byDay[d.Day.Format(time.DateOnly)] = d
	}
	for d := since; !d.After(now); d = d.AddDate(0, 0, 1) {
		k := d.Format(time.DateOnly)
		a := byDay[k]
		out.Activity = append(out.Activity, &provav1.ActivityDay{Day: k, Proofs: a.Proofs, Passed: a.Passed, Failed: a.Failed, Bytes: a.Bytes})
	}
	for _, a := range authors {
		out.ByAuthor = append(out.ByAuthor, &provav1.AuthorActivity{Kind: a.Kind, Id: a.ID, Name: a.Name, SponsorName: a.SponsorName,
			Proofs: a.Proofs, Passed: a.Passed, Failed: a.Failed, Bytes: a.Bytes})
	}
	for _, a := range apps {
		out.ActivityByApplication = append(out.ActivityByApplication, &provav1.ApplicationActivity{ApplicationId: idOrEmpty(a.ID), Name: a.Name,
			Proofs: a.Proofs, Passed: a.Passed, Failed: a.Failed, Bytes: a.Bytes})
	}

	if s.o.StorageQuota != nil {
		q, err := s.o.StorageQuota(ctx, p.OrgID)
		if err != nil {
			s.log.Warn("storage quota", "err", err)
		} else if q.LimitBytes > 0 {
			team, err := s.st.TeamStorageBytes(ctx, p.OrgID)
			if err != nil {
				return nil, storeErr(err, "usage")
			}
			out.Quota = &provav1.StorageQuota{LimitBytes: q.LimitBytes, TeamBytes: team, Label: q.Label, ManageUrl: q.ManageURL,
				UsedBytes: q.UsedBytes, Detail: q.Detail}
		}
	}
	return connect.NewResponse(out), nil
}
