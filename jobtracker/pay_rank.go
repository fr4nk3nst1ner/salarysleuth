package main

import (
	"sort"
	"strings"
)

// A label needs more to compare with than a typical range does.
const (
	minRankRoles     = 20
	minRankEmployers = 8
)

// paidRoles is what one group of similar jobs pays. Every employer counts the
// same, however many jobs it posts: a few large ones would set the scale.
type paidRoles struct {
	pay       []float64 // Sorted.
	below     []float64 // below[i] is the weight of the first i.
	employers map[string][]float64
}

func employerOf(job Job) string { return strings.ToLower(strings.TrimSpace(job.Company)) }

func (p *paidRoles) sum() {
	type role struct{ pay, weight float64 }
	var roles []role
	for _, pay := range p.employers {
		for _, amount := range pay {
			roles = append(roles, role{amount, 1 / float64(len(pay))})
		}
	}
	sort.Slice(roles, func(i, j int) bool { return roles[i].pay < roles[j].pay })
	p.pay, p.below = make([]float64, len(roles)), make([]float64, len(roles)+1)
	for i, r := range roles {
		p.pay[i], p.below[i+1] = r.pay, p.below[i]+r.weight
	}
}

// rank is the share of other employers' pay, 1 to 99, that an amount beats.
func (p *paidRoles) rank(amount float64, employer string) (rank, employers int) {
	own := p.employers[employer]
	employers = len(p.employers)
	if len(own) > 0 {
		employers--
	}
	if employers < minRankEmployers || len(p.pay)-len(own) < minRankRoles {
		return 0, 0
	}
	first := sort.SearchFloat64s(p.pay, amount)
	after := sort.Search(len(p.pay), func(i int) bool { return p.pay[i] > amount })
	weight := (p.below[first] + p.below[after]) / 2 // Equal pay counts half.
	for _, pay := range own {
		if pay < amount {
			weight -= 1 / float64(len(own))
		} else if pay == amount {
			weight -= 0.5 / float64(len(own))
		}
	}
	return min(max(int(weight/float64(employers)*100+0.5), 1), 99), employers
}

// rankPay says how each job's pay compares with US jobs of the same level, in
// the same specialty when enough of them post pay. Very wide ranges say too
// little to compare.
func rankPay(jobs []TaggedJob, specialties bool) []TaggedJob {
	middle := func(job TaggedJob) float64 {
		if !dollarPay(job) || job.Tags.Level == "" || job.Tags.PayHigh > 2*job.Tags.PayLow {
			return 0
		}
		return (job.Tags.PayLow + job.Tags.PayHigh) / 2
	}
	groupsOf := func(job TaggedJob) []string {
		groups := []string{""}
		if specialties {
			groups = append(groups, job.Tags.Categories...)
		}
		return groups
	}
	groups := make(map[string]*paidRoles)
	counted := make(map[string]bool)
	for _, job := range jobs {
		amount, employer := middle(job), employerOf(job.Job)
		if amount == 0 || employer == "" || job.Tags.IsExcluded && specialties {
			continue
		}
		role := employer + "|" + strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(job.Job.Title), " "))
		if counted[role] { // Once, however many places list it.
			continue
		}
		counted[role] = true
		for _, group := range groupsOf(job) {
			key := job.Tags.Level + "|" + group
			if groups[key] == nil {
				groups[key] = &paidRoles{employers: make(map[string][]float64)}
			}
			groups[key].employers[employer] = append(groups[key].employers[employer], amount)
		}
	}
	for _, group := range groups {
		group.sum()
	}
	for i := range jobs {
		amount := middle(jobs[i])
		if amount == 0 {
			continue
		}
		tags := &jobs[i].Tags
		for _, name := range groupsOf(jobs[i]) {
			group := groups[tags.Level+"|"+name]
			if group == nil {
				continue
			}
			rank, employers := group.rank(amount, employerOf(jobs[i].Job))
			// A specialty is closer than the whole level; the best covered one wins.
			if rank > 0 && (tags.PayRank == 0 || tags.PayGroup == "" || employers > tags.PayEmployers || employers == tags.PayEmployers && name < tags.PayGroup) {
				tags.PayRank, tags.PayGroup, tags.PayEmployers = rank, name, employers
			}
		}
	}
	return jobs
}
