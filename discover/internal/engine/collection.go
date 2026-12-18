package engine

import "sort"

// syncCollection makes the media server collection hold exactly the pool
// shows it already knows about; new shows appear once their first file is
// scanned.
func (r *run) syncCollection() error {
	want := map[string]bool{}
	for _, e := range r.state.Pool() {
		if id, ok := r.history.seriesID[e.TMDBID]; ok {
			want[id] = true
		}
	}
	name := r.cfg.CollectionName
	colID, have, err := r.media.Collection(r.ctx, name)
	if err != nil {
		return err
	}
	if colID == "" {
		if len(want) == 0 {
			return nil
		}
		ids := sortedKeys(want)
		return r.act("create collection", func() error {
			return r.media.CreateCollection(r.ctx, name, ids)
		}, "name", name, "shows", len(ids))
	}

	haveSet := map[string]bool{}
	var toRemove []string
	for _, id := range have {
		haveSet[id] = true
		if !want[id] {
			toRemove = append(toRemove, id)
		}
	}
	var toAdd []string
	for _, id := range sortedKeys(want) {
		if !haveSet[id] {
			toAdd = append(toAdd, id)
		}
	}
	if len(toAdd) > 0 {
		err := r.act("add to collection", func() error {
			return r.media.AddToCollection(r.ctx, colID, toAdd)
		}, "name", name, "shows", len(toAdd))
		if err != nil {
			return err
		}
	}
	if len(toRemove) > 0 {
		return r.act("remove from collection", func() error {
			return r.media.RemoveFromCollection(r.ctx, colID, toRemove)
		}, "name", name, "shows", len(toRemove))
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
