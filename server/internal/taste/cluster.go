package taste

import (
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
)

// Member is one traveller who can be grouped: their id and usual taste.
type Member struct {
	UserID string
	Taste  map[string]float64
}

// Type is one traveller type: a stable id, a label made from its top
// tags, its centre (mean taste) and its members.
type Type struct {
	ID       string
	Label    string
	TopTags  []string
	Centroid map[string]float64
	Members  []Assignment
}

// Assignment is one member of a type and how close they are to its centre
// (cosine similarity, 0..1).
type Assignment struct {
	UserID     string
	Similarity float64
}

// Group works out the traveller types: k-means (cosine) on the members'
// tastes. The number of types is the one whose groups fit their members
// best, at most MaxTypes and never more than leave MinGroupSize members
// each. A group smaller than MinGroupSize is dissolved and its members
// join the closest bigger type, so a type never points to a handful of
// people. Fewer than 2*MinGroupSize members with a taste gives no types.
//
// It is deterministic for the same members (fixed seed, members sorted by
// id). A new type keeps the id of the previous type it is closest to
// (cosine >= 0.75), so heat maps and the admin page don't reshuffle every
// run; otherwise it gets newID(). labels maps tag slug -> label.
func (c Config) Group(members []Member, previous []Type, labels map[string]string, newID func() string) []Type {
	c = c.WithDefaults()
	var ms []Member
	for _, m := range members {
		if norm(m.Taste) > 0 {
			ms = append(ms, m)
		}
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].UserID < ms[j].UserID })
	kmax := len(ms) / c.MinGroupSize
	if kmax > c.MaxTypes {
		kmax = c.MaxTypes
	}
	if kmax < 2 {
		return nil
	}
	vecs := make([]map[string]float64, len(ms))
	for i, m := range ms {
		vecs[i] = unit(m.Taste)
	}

	// Pick how many types on an even sample (so a big user base stays
	// quick): the k whose groups fit their members best, a bigger k only
	// when it fits clearly better (+0.01 mean similarity).
	sample := vecs
	minSize := c.MinGroupSize
	if len(vecs) > sampleSize {
		step := float64(len(vecs)) / sampleSize
		sample = make([]map[string]float64, 0, sampleSize)
		for i := 0; i < sampleSize; i++ {
			sample = append(sample, vecs[int(float64(i)*step)])
		}
		minSize = int(math.Ceil(float64(c.MinGroupSize) * sampleSize / float64(len(vecs))))
	}
	bestK, bestFit := 0, -1.0
	for k := 2; k <= kmax; k++ {
		_, _, fit, kept := cluster(sample, k, minSize)
		if kept >= 2 && fit > bestFit+0.01 {
			bestK, bestFit = k, fit
		}
	}
	if bestK == 0 {
		return nil
	}
	assign, centres, _, kept := cluster(vecs, bestK, c.MinGroupSize)
	if kept < 2 {
		return nil
	}

	var out []Type
	for j := range centres {
		var mem []Assignment
		var raw []map[string]float64
		for i, a := range assign {
			if a == j {
				mem = append(mem, Assignment{UserID: ms[i].UserID, Similarity: round4(math.Max(0, dot(vecs[i], centres[j])))})
				raw = append(raw, ms[i].Taste)
			}
		}
		if len(mem) < c.MinGroupSize {
			continue
		}
		centroid := meanOf(raw)
		out = append(out, Type{Centroid: centroid, TopTags: Top(centroid, 3), Members: mem})
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i].Members) > len(out[j].Members) })

	// Stable ids: match each new type to the closest unused previous one.
	used := map[string]bool{}
	for i := range out {
		bestID, bestSim := "", 0.75
		for _, p := range previous {
			if used[p.ID] {
				continue
			}
			if s := cosine(out[i].Centroid, p.Centroid); s >= bestSim {
				bestID, bestSim = p.ID, s
			}
		}
		if bestID == "" {
			bestID = newID()
		}
		used[bestID] = true
		out[i].ID = bestID
	}
	nameTypes(out, labels)
	return out
}

// Label is a type's name from its top tags: "Beach & nightlife lovers",
// "Hiking, culture & street food lovers".
func Label(top []string, labels map[string]string) string {
	if len(top) == 0 {
		return "Travellers"
	}
	names := make([]string, len(top))
	for i, t := range top {
		n := labels[t]
		if n == "" {
			n = strings.ReplaceAll(t, "_", " ")
		}
		if i > 0 {
			n = strings.ToLower(n)
		} else if n != "" {
			n = strings.ToUpper(n[:1]) + n[1:]
		}
		names[i] = n
	}
	var s string
	switch len(names) {
	case 1:
		s = names[0]
	default:
		s = strings.Join(names[:len(names)-1], ", ") + " & " + names[len(names)-1]
	}
	return s + " lovers"
}

func nameTypes(ts []Type, labels map[string]string) {
	seen := map[string]int{}
	for i := range ts {
		l := Label(ts[i].TopTags, labels)
		seen[l]++
		if n := seen[l]; n > 1 {
			l = l + " " + strconv.Itoa(n)
		}
		ts[i].Label = l
	}
}

const sampleSize = 5000

// cluster runs k-means (cosine) and then dissolves groups smaller than
// minSize, moving their members to the closest group that is big enough
// (it can only grow, so it stays big enough). It returns each member's
// group, the centres, the mean similarity of members to their centre and
// how many groups are left.
func cluster(vecs []map[string]float64, k, minSize int) ([]int, []map[string]float64, float64, int) {
	centres := seed(vecs, k)
	k = len(centres)
	assign := make([]int, len(vecs))
	nearest := func(v map[string]float64, ok func(int) bool) int {
		best, bestSim := -1, -2.0
		for j, ctr := range centres {
			if !ok(j) {
				continue
			}
			if s := dot(v, ctr); s > bestSim {
				best, bestSim = j, s
			}
		}
		return best
	}
	all := func(int) bool { return true }
	for iter := 0; iter < 30; iter++ {
		changed := false
		for i, v := range vecs {
			if best := nearest(v, all); iter == 0 || assign[i] != best {
				changed = true
				assign[i] = best
			}
		}
		centres = means(vecs, assign, k, centres)
		if !changed {
			break
		}
	}
	size := make([]int, k)
	for _, a := range assign {
		size[a]++
	}
	big := func(j int) bool { return size[j] >= minSize }
	kept := 0
	for j := range size {
		if big(j) {
			kept++
		}
	}
	if kept == 0 {
		return assign, centres, 0, 0
	}
	for i, v := range vecs {
		if !big(assign[i]) {
			assign[i] = nearest(v, big)
		}
	}
	centres = means(vecs, assign, k, centres)
	var sum float64
	for i, v := range vecs {
		sum += dot(v, centres[assign[i]])
	}
	return assign, centres, sum / float64(len(vecs)), kept
}

// seed is k-means++ with a fixed seed: the first centre is the first
// member, each next one is drawn with probability by its distance to the
// nearest centre so far.
func seed(vecs []map[string]float64, k int) []map[string]float64 {
	rng := rand.New(rand.NewSource(42))
	centres := []map[string]float64{vecs[0]}
	for len(centres) < k {
		d := make([]float64, len(vecs))
		var total float64
		for i, v := range vecs {
			best := 2.0
			for _, c := range centres {
				if x := 1 - dot(v, c); x < best {
					best = x
				}
			}
			d[i] = best * best
			total += d[i]
		}
		if total == 0 {
			break
		}
		r := rng.Float64() * total
		pick := len(vecs) - 1
		for i, x := range d {
			if r -= x; r <= 0 {
				pick = i
				break
			}
		}
		centres = append(centres, vecs[pick])
	}
	return centres
}

func means(vecs []map[string]float64, assign []int, k int, prev []map[string]float64) []map[string]float64 {
	out := make([]map[string]float64, len(prev))
	groups := make([][]map[string]float64, k)
	for i, a := range assign {
		groups[a] = append(groups[a], vecs[i])
	}
	for j := range prev {
		if j < k && len(groups[j]) > 0 {
			out[j] = unit(meanOf(groups[j]))
		} else {
			out[j] = prev[j]
		}
	}
	return out
}

func meanOf(vs []map[string]float64) map[string]float64 {
	out := map[string]float64{}
	if len(vs) == 0 {
		return out
	}
	for _, v := range vs {
		for k, x := range v {
			out[k] += x
		}
	}
	for k := range out {
		out[k] = round4(out[k] / float64(len(vs)))
		if out[k] == 0 {
			delete(out, k)
		}
	}
	return out
}

func dot(a, b map[string]float64) float64 {
	if len(a) > len(b) {
		a, b = b, a
	}
	var s float64
	for k, v := range a {
		s += v * b[k]
	}
	return s
}

func norm(a map[string]float64) float64 { return math.Sqrt(dot(a, a)) }

func unit(a map[string]float64) map[string]float64 {
	n := norm(a)
	out := make(map[string]float64, len(a))
	if n == 0 {
		return out
	}
	for k, v := range a {
		out[k] = v / n
	}
	return out
}

func cosine(a, b map[string]float64) float64 {
	na, nb := norm(a), norm(b)
	if na == 0 || nb == 0 {
		return 0
	}
	return dot(a, b) / (na * nb)
}

// Closest is the type whose centre is closest to a taste, with the
// similarity; "" when there are no types or the taste is empty. Used for
// a traveller who joined after the last grouping.
func Closest(taste map[string]float64, types []Type) (string, float64) {
	best, bestSim := "", 0.0
	for _, t := range types {
		if s := cosine(taste, t.Centroid); s > bestSim {
			best, bestSim = t.ID, s
		}
	}
	return best, round4(bestSim)
}
