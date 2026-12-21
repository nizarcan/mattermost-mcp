package mcpserver

import (
	"context"
	"sort"
	"sync"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

type categoryInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type gatheredChannels struct {
	me         *mm.User
	teams      []mm.Team
	channels   []*mm.Channel
	teamNames  map[string]string
	members    map[string]mm.ChannelMember
	categories map[string]categoryInfo
}

type teamBundle struct {
	team       mm.Team
	channels   []mm.Channel
	members    []mm.ChannelMember
	categories []mm.SidebarCategory
	chErr      error
}

// gatherMyChannels fetches the current user's teams, team channels, channel
// memberships (mute state, mention counts), sidebar categories, and — when
// includeDMs is true — DM/group channels referenced by sidebar categories.
// Per-team requests run in parallel.
func (a *App) gatherMyChannels(ctx context.Context, includeDMs bool) (*gatheredChannels, error) {
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	teams, err := a.Client.GetMyTeams(ctx)
	if err != nil {
		return nil, err
	}
	bundles := make([]teamBundle, len(teams))
	var wg sync.WaitGroup
	for i := range teams {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			team := teams[idx]
			b := teamBundle{team: team}
			b.channels, b.chErr = a.Client.GetChannelsForTeamForUser(ctx, me.ID, team.ID)
			b.members, _ = a.Client.GetChannelMembershipsForUser(ctx, me.ID, team.ID)
			if includeDMs {
				b.categories, _ = a.Client.GetSidebarCategories(ctx, me.ID, team.ID)
			}
			bundles[idx] = b
		}(i)
	}
	wg.Wait()

	out := &gatheredChannels{
		me:         me,
		teams:      teams,
		teamNames:  make(map[string]string, len(teams)),
		members:    make(map[string]mm.ChannelMember),
		categories: make(map[string]categoryInfo),
	}
	seen := make(map[string]bool)
	var firstErr error
	anyTeamOK := false
	for i := range teams {
		out.teamNames[teams[i].ID] = teams[i].Name
	}
	var unknownDMIDs []string
	unknownSeen := make(map[string]bool)
	for i := range bundles {
		b := &bundles[i]
		if b.chErr != nil {
			if firstErr == nil {
				firstErr = b.chErr
			}
			continue
		}
		anyTeamOK = true
		for j := range b.channels {
			ch := &b.channels[j]
			if seen[ch.ID] {
				continue
			}
			seen[ch.ID] = true
			out.channels = append(out.channels, ch)
		}
		for _, m := range b.members {
			out.members[m.ChannelID] = m
		}
		cats := append([]mm.SidebarCategory(nil), b.categories...)
		sort.SliceStable(cats, func(x, y int) bool {
			if cats[x].SortOrder != cats[y].SortOrder {
				return cats[x].SortOrder < cats[y].SortOrder
			}
			return cats[x].DisplayName < cats[y].DisplayName
		})
		for _, cat := range cats {
			for _, cid := range cat.ChannelIDs {
				if _, ok := out.categories[cid]; !ok {
					out.categories[cid] = categoryInfo{ID: cat.ID, Name: cat.DisplayName, Type: cat.Type}
				}
				if includeDMs && !seen[cid] && !unknownSeen[cid] {
					unknownSeen[cid] = true
					unknownDMIDs = append(unknownDMIDs, cid)
				}
			}
		}
	}
	if len(teams) > 0 && !anyTeamOK && firstErr != nil {
		return nil, firstErr
	}
	if includeDMs && len(unknownDMIDs) > 0 {
		for _, ch := range a.fetchChannelsByIDs(ctx, unknownDMIDs, 8) {
			if seen[ch.ID] {
				continue
			}
			if ch.Type != "D" && ch.Type != "G" {
				continue // category entries for inaccessible/archived team channels
			}
			seen[ch.ID] = true
			out.channels = append(out.channels, ch)
		}
	}
	return out, nil
}

func (a *App) fetchChannelsByIDs(ctx context.Context, ids []string, workers int) []*mm.Channel {
	if workers <= 0 {
		workers = 4
	}
	sem := make(chan struct{}, workers)
	results := make([]*mm.Channel, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, channelID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ch, err := a.Client.GetChannel(ctx, channelID); err == nil {
				results[idx] = ch
			}
		}(i, id)
	}
	wg.Wait()
	out := make([]*mm.Channel, 0, len(results))
	for _, ch := range results {
		if ch != nil {
			out = append(out, ch)
		}
	}
	return out
}

// fetchUnreads fetches per-channel unread counts concurrently. Channels whose
// unread lookup fails are omitted from the map.
func (a *App) fetchUnreads(ctx context.Context, meID string, channels []*mm.Channel) map[string]*mm.ChannelUnread {
	const workers = 8
	sem := make(chan struct{}, workers)
	var mu sync.Mutex
	out := make(map[string]*mm.ChannelUnread, len(channels))
	var wg sync.WaitGroup
	for _, ch := range channels {
		wg.Add(1)
		go func(c *mm.Channel) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			u, err := a.Client.GetChannelUnread(ctx, meID, c.ID)
			if err != nil || u == nil {
				return
			}
			mu.Lock()
			out[c.ID] = u
			mu.Unlock()
		}(ch)
	}
	wg.Wait()
	return out
}

func (a *App) fetchChannelMember(ctx context.Context, ch *mm.Channel, meID string, members map[string]mm.ChannelMember) (mm.ChannelMember, bool) {
	if m, ok := members[ch.ID]; ok {
		return m, true
	}
	m, err := a.Client.GetChannelMember(ctx, ch.ID, meID)
	if err != nil {
		return mm.ChannelMember{ChannelID: ch.ID, UserID: meID}, false
	}
	members[ch.ID] = *m
	return *m, true
}
