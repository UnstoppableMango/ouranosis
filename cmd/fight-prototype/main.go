// Command fight-prototype is a throwaway terminal fight. It exists to judge
// whether a turn-based encounter makes trained stats pay off, and nothing
// should import it or grow from it.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/unmango/game/num"

	"github.com/unstoppablemango/ouranosis/pkg/character"
	"github.com/unstoppablemango/ouranosis/pkg/game"
	"github.com/unstoppablemango/ouranosis/pkg/save"
	"github.com/unstoppablemango/ouranosis/pkg/training"
)

var (
	ctx   = context.Background()
	in    = bufio.NewScanner(os.Stdin)
	names = []string{"rat", "wolf", "bandit", "ogre", "wyrm"}
	// A real fight needs paths declared in pkg/character. These are scratch.
	foePath = "prototype/foe/"
)

type foe struct {
	name                          string
	tier                          int64
	hp, power, armor, speed, wits int64
	rng                           *rand.Rand
	plan                          []string
}

func newFoe(calc game.Calculator, tier int64) *foe {
	name := names[tier-1]
	sub, err := calc.Derive(ctx, foePath+name)
	check(err)
	r := rand.New(rand.NewPCG(sub, 0))
	return &foe{
		name: name, tier: tier, rng: r,
		hp:    14*tier + r.Int64N(6),
		power: 2 + 2*tier + r.Int64N(3),
		armor: tier - 1 + r.Int64N(2),
		speed: 3 + 3*tier + r.Int64N(3),
		wits:  3 + 3*tier + r.Int64N(3),
	}
}

func (f *foe) String() string {
	return fmt.Sprintf("%s (tier %d)  hp %d  power %d  armor %d  speed %d  wits %d",
		f.name, f.tier, f.hp, f.power, f.armor, f.speed, f.wits)
}

// intent is fixed by the foe's seed, so the same foe always fights the same way.
func (f *foe) intent(turn int) string {
	for len(f.plan) <= turn {
		next := "attack"
		switch roll := f.rng.IntN(10); {
		case len(f.plan) > 0 && f.plan[len(f.plan)-1] == "wind up":
			next = "heavy attack"
		case roll >= 7:
			next = "wind up"
		case roll >= 5:
			next = "guard"
		}
		f.plan = append(f.plan, next)
	}
	return f.plan[turn]
}

type player struct {
	ch    *character.Character
	calc  game.Calculator
	bonus map[character.Stat]int64
	coins int64
}

func (p *player) level(s character.Stat) int64 {
	sess := training.Session{Calc: p.calc, Stat: s, Base: p.ch.Base[s], Progress: p.ch.Progress[s]}
	lvl, err := sess.Level(ctx)
	check(err)
	return lvl + p.bonus[s]
}

func (p *player) sheet() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s the %s ", p.ch.Name, p.ch.Class)
	for _, s := range character.Stats {
		fmt.Fprintf(&b, " %s %d", s, p.level(s))
	}
	fmt.Fprintf(&b, "  coins %d", p.coins)
	return b.String()
}

func (p *player) fight(f *foe) {
	str, agi, mind := p.level(character.Strength), p.level(character.Agility), p.level(character.Mind)
	hp, charge := 10+str+agi+mind, int64(0)
	used := map[character.Stat]int64{}

	for turn := 0; hp > 0 && f.hp > 0; turn++ {
		fmt.Printf("\nturn %d  you: hp %d charge %d  |  %s\n", turn+1, hp, charge, f)
		fmt.Printf("  the %s will %s", f.name, f.intent(turn))
		if mind >= f.wits {
			fmt.Printf(", then %s", f.intent(turn+1))
		}
		fmt.Println()

		act := ask("  [s]trike  [f]ocus  [e]vade  [r]un > ")
		switch act {
		case "s":
			dmg := str - f.armor
			if f.intent(turn) == "guard" {
				dmg /= 2
			}
			if charge > 0 {
				dmg = str + 2*charge
				used[character.Mind]++
			}
			dmg, charge = max(dmg, 1), 0
			f.hp -= dmg
			used[character.Strength]++
			fmt.Printf("  you strike for %d\n", dmg)
		case "f":
			charge += mind
			fmt.Printf("  you focus; the next strike adds %d and ignores armor and guard\n", 2*charge)
		case "e":
		case "r":
			fmt.Println("  you run")
			return
		default:
			turn--
			continue
		}
		if f.hp <= 0 {
			break
		}

		hit := map[string]int64{"attack": f.power, "heavy attack": 3 * f.power}[f.intent(turn)]
		if act == "e" && hit > 0 {
			avoided := hit * min(agi, f.speed) / f.speed
			hit -= avoided
			f.hp -= agi / 2
			used[character.Agility]++
			fmt.Printf("  you evade %d damage and counter for %d\n", avoided, agi/2)
		} else if act == "e" {
			fmt.Println("  you evade nothing")
		}
		if hit > 0 {
			hp -= hit
			fmt.Printf("  the %s hits you for %d\n", f.name, hit)
		}
	}

	won := f.hp <= 0
	xp := 60 * f.tier
	if won {
		p.coins += 5 * f.tier
		fmt.Printf("\nyou beat the %s and take %d coins\n", f.name, 5*f.tier)
	} else {
		xp /= 4
		fmt.Printf("\nthe %s beats you; you lose nothing but the time\n", f.name)
	}
	var total int64
	for _, n := range used {
		total += n
	}
	for _, s := range character.Stats {
		if used[s] == 0 {
			continue
		}
		before, gain := p.level(s), xp*used[s]/total
		p.ch.Progress[s].Earned = p.ch.Progress[s].Earned.Add(num.FromInt(gain))
		fmt.Printf("  %s +%d experience (level %d to %d)\n", s, gain, before, p.level(s))
	}
}

func ask(prompt string) string {
	fmt.Print(prompt)
	if !in.Scan() {
		fmt.Println()
		os.Exit(0)
	}
	return strings.ToLower(strings.TrimSpace(in.Text()))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	server := flag.String("server", "", "framework server URL; empty computes in process")
	seed := flag.Int64("seed", 1, "root seed when computing in process")
	savePath := flag.String("save", save.DefaultPath(), "save file to read the character from; never written")
	class := flag.String("class", "warrior", "class to roll when there is no save")
	bonus := map[character.Stat]*int64{}
	for _, s := range character.Stats {
		bonus[s] = flag.Int64(string(s), 0, "levels to add to "+string(s)+", to feel the difference")
	}
	flag.Parse()

	p := &player{bonus: map[character.Stat]int64{}}
	for s, v := range bonus {
		p.bonus[s] = *v
	}
	p.calc = game.Local{Seed: *seed}
	if *server != "" {
		p.calc = game.New(*server)
	}
	var err error
	if p.ch, err = save.Load(*savePath); err != nil {
		p.ch, err = character.Create(ctx, p.calc, "Stranger", character.Class(*class), time.Now())
		check(err)
	}

	fmt.Println("PROTOTYPE: a stat-driven fight. Nothing here is saved.")
	for {
		fmt.Printf("\n%s\n", p.sheet())
		for i := range names {
			fmt.Printf("  %d. %s\n", i+1, newFoe(p.calc, int64(i+1)))
		}
		var tier int64
		if pick := ask("fight which foe? (q quits) > "); pick == "q" {
			return
		} else if fmt.Sscan(pick, &tier); tier < 1 || tier > int64(len(names)) {
			continue
		}
		p.fight(newFoe(p.calc, tier))
	}
}
