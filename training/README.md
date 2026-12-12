# GFD training league

Bots trained on the real GoblinFoxDragon server, for the race to level 10 (SHANKPIT Dec 9 plan, section 14, "train on a real GFD
server"). The design is D2's (`DEADWEIGHT_2/training`), carried over to a different game.

| File | What |
|---|---|
| `../apps2/mud/training_step.go` | `POST /api/training/step` on a `--training --fast-forward --lockstep` server: actions in, observations, masks and counters out |
| `build.sh` | builds `../build/gfd-mud`, the same binary as the live server |
| `gfd_env.py` | gymnasium env over the training step; `HeuristicPolicy` (the farmer, and the eval baseline), `DuelistPolicy` (the farmer that also challenges), `MixedHeuristic` (one or the other each episode: the league's heuristic slot) and `RandomPolicy` |
| `gfd_train.py` | 3-role PFSP league (MAIN / MAIN_EXPLOITER / LEAGUE_EXPLOITER), MaskablePPO, one server per role, `--dry-run` |
| `rl_league.py` | copied unchanged from DEADWEIGHT_2 (PFSP, Elo, snapshots) |
| `rl_registry.py` | IDUNA checkpoint registry client, `GAME="gfd"`, agent `GFD-RL`; `LocalRegistry` when no IDUNA is given |

## The race

Each episode starts two fresh level-1 characters in the same zone: the trainee and an opponent driven by a league member's policy (or
the heuristic). One env step is one training step that moves both and then runs 4 game ticks (4 game seconds). The first to reach level
10 wins; after `--max-steps` (1500) the one with more total XP wins. Characters are never reused: the training IDUNA keeps a level
after a character leaves, so each episode's ids carry a per-process nonce.

**Observation (`gfd-v1`, 29 numbers):** level and progress, HP, MP, TP, KO, resting; the current target; the zone's mobs (count, the
nearest, the weakest); duel state; the other player; the zone's exits; whether this is the town.

**Actions (16, masked by the server):** wait, attack nearest, attack weakest, weapon skill, rest, cure, stop, home, duel challenge,
duel accept, and the six exits. Targets are picked by rule, so the action space stays fixed whatever is in the zone.

**Reward:** +1 per level, XP / 500, +1 a duel won, -1 a duel lost, -0.5 a KO, and +5 / -5 / 0 for the race.

## Run

```bash
bash build.sh
python3 -m unittest discover -p "test_*.py"                    # stdlib only; the env tests start a real server
python3 gfd_train.py --dry-run --generations 2 --episodes 4    # random policy, real servers, league + registry wiring
pip install sb3-contrib                                        # MaskablePPO (pulls torch + gymnasium)
python3 -u gfd_train.py --generations 50 --timesteps 8192 --save-freq 5 \
    --registry-url https://okemily.com --resume-from-registry --source-location <where>
```

The servers' output goes to `<league-dir>/server_<api port>.log`.

## Measured (2026-12-12, 2 CPUs)

- About 750 env steps a second with two bots (about 3,000 game seconds a real second).
- The heuristic beats a random policy in nearly every race.
- 3 generations of 4,096 PPO steps per role (about 3 minutes): MAIN went from 2/6 to 6/6 races won against the heuristic, reaching
  level 10 every time.
- IDUNA takes `gfd` checkpoints (`/api/v1/game-checkpoints/gfd`, agent `GFD-RL`, IDUNA@fff38b3), and the Colab worker has a `gfd`
  adapter (IDUNA@d746bdb): request a `gfd` run in NOCK's Training tab and a Colab worker builds this repo and runs the league.
- End to end on 2026-12-12, against a local IDUNA built from IDUNA@2011299 (scratch database, the real Back Office login, a real
  training token minted through NOCK's API): a queued `gfd` run was claimed by `colab_worker.py`, which fetched this repo at 237fc13,
  built it and ran 3 generations. IDUNA recorded the run as succeeded and holds 9 checkpoints (3 roles × 3 generations, each a real
  PPO model zip with Elo, generation and `colab-job-1`), all logged against the token. A second run, with no local league data,
  resumed all three roles from the registry at generation 3 and finished generation 4. Not yet done on Colab itself or the live IDUNA.

## On the live server

`apps2/mud/league_bots.go`: `data/league_bots.json` puts 3 league bots (MossBot, KestrelBot, BrindleBot) on the live server. They play
the registry's **active** checkpoint (NOCK -> GFD -> AI Opponents -> Set as opponent), re-checked every minute, using the weights
blob every checkpoint now carries (`gfd_export.py`); with none active they play the heuristic farmer. Checkpoints pushed before this
change have no weights, so the first run after it is the first one the bots can play. They never challenge people; people can
challenge them.

## Not yet

- Whether the bots learn to duel well. The league's heuristic slot is now half farmers, half duelists (who challenge whenever both
  players are healthy and free), and in a duel the scripted bots only fight the duel. Duelist vs farmer: 20 to 60 duels a race, won
  and lost on both sides, and the duelist usually loses the race (duels cost time). That gives the learner the trade-off, but no long
  run has been done yet.
- Bots on the duel ladder (plan 14b step 7): a duel with a league bot is unrated, because it is a headless session.
- The mods rule (plan section 10): the observation, mask and reward are Go and Python, not PARENA mods.
