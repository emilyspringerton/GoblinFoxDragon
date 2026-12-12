#!/usr/bin/env python3
"""GFD race env: a client of the real MUD server's training step (apps2/mud/training_step.go), so the bot plays the real game.

The server runs as `mud --training --fast-forward --lockstep` (an empty world, in-memory IDUNA, a game clock that moves only when we
say). One env step is one POST /api/training/step that moves BOTH bots: the trainee's action (from the learner) and the opponent's
(from `opp_policy`, a league member or the heuristic), then advances TICKS game ticks of the real game loop.

EPISODE: the race to level 10 (SHANKPIT Dec 9 plan, section 14 "direction change"). Two fresh level-1 characters start in the same
  zone; the episode ends when either reaches TARGET_LEVEL (the first one wins), or after max_steps (the one with more total XP wins;
  equal is a tie). reset() sends both old characters away ("leave") and starts two new ones.
OBSERVATION (gfd-v1, 29 floats in [-1, 1]): level, level progress, HP/MP/TP, KO, resting, the current target, the zone's mobs, duel
  state, the other player, the zone's exits. The server sends the names and sizes; this env checks the spec instead of hard-coding them.
ACTION: Discrete(16): wait, attack nearest, attack weakest, weapon skill, rest, cure, stop, home, duel challenge, duel accept, six
  exits. ACTION MASK (action_masks()) is the server's, so a masked policy never sends an illegal action (the server would ignore it).
REWARD: levels gained (+1 each) + XP gained / XP_SCALE, duel won +DUEL_WIN, lost -DUEL_LOSS, KO'd -KO_PENALTY, and at the end
  +RACE_WIN / -RACE_WIN / 0. The duel terms are the plan's win-rate term: without them a bot only farms.
INFO match_result: 1 win, 0 loss, 2 tie -- the shape rl_league.py's PFSP bookkeeping uses.

stdlib only for the client; gymnasium + numpy for the gym interface. `python3 gfd_env.py --smoke --api-port N` plays two heuristic
bots against a running server.
"""
import argparse
import itertools
import json
import random
import urllib.request
import uuid

try:  # optional
    import gymnasium as gym
    import numpy as np
    _Base = gym.Env
except ImportError:  # pragma: no cover
    gym = np = None
    _Base = object

SPEC = "gfd-v1"
TICKS = 4            # game ticks (1 s each) per env step
TARGET_LEVEL = 10
MAX_STEPS = 1500     # 6000 game seconds: a timeout, not the expected length
XP_SCALE = 500.0
DUEL_WIN, DUEL_LOSS, KO_PENALTY, RACE_WIN = 1.0, 1.0, 0.5, 5.0

# action indices (gfd-v1; checked against the server's action_names on the first step)
WAIT, ATTACK_NEAREST, ATTACK_WEAKEST, WEAPON_SKILL, REST, CURE, STOP, HOME, CHALLENGE, ACCEPT, GO_NORTH = range(11)
ACTION_NAMES = ["wait", "attack_nearest", "attack_weakest", "weapon_skill", "rest", "cure", "stop", "home",
                "duel_challenge", "duel_accept", "go_north", "go_south", "go_east", "go_west", "go_up", "go_down"]
N_ACTIONS = len(ACTION_NAMES)
OBS_NAMES = ["level", "level_progress", "hp", "mp", "has_mp", "tp", "ko", "resting",
             "has_target", "target_hp", "target_dist",
             "mobs_in_zone", "nearest_mob_hp", "nearest_mob_dist", "weakest_mob_hp",
             "in_duel", "duel_pending_for_me", "duel_pending_from_me", "duel_opp_hp",
             "other_player_in_zone", "other_player_hp", "other_player_level_diff",
             "exit_north", "exit_south", "exit_east", "exit_west", "exit_up", "exit_down", "in_town"]
OBS_DIM = len(OBS_NAMES)
O = {n: i for i, n in enumerate(OBS_NAMES)}


class StepClient:
    """POST /api/training/step on one server."""

    def __init__(self, host="127.0.0.1", api_port=7171, timeout=30.0):
        self.url = f"http://{host}:{api_port}/api/training/step"
        self.timeout = timeout

    def step(self, actions, ticks=TICKS, leave=()):
        body = json.dumps({"actions": actions, "ticks": ticks, "leave": list(leave)}).encode()
        req = urllib.request.Request(self.url, data=body, method="POST", headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            r = json.loads(resp.read().decode())
        if r["spec"] != SPEC or r["obs_dim"] != OBS_DIM or r["action_names"] != ACTION_NAMES or r["obs_names"] != OBS_NAMES:
            raise RuntimeError(f"server speaks {r['spec']} ({r['obs_dim']} obs, {r['n_actions']} actions); this env is {SPEC}")
        for bid, b in r["bots"].items():
            if b.get("error"):
                raise RuntimeError(f"bot {bid}: {b['error']}")
        return r


_episode_ids = itertools.count(1)
# The training IDUNA keeps a character's level after it leaves, so an episode must never reuse a character id on the same server:
# ids carry this process's nonce as well as a counter.
_NONCE = uuid.uuid4().hex[:8]


class GfdRaceEnv(_Base):
    """The trainee races an opponent bot to TARGET_LEVEL on a --lockstep server. opp_policy(obs, mask) -> action."""

    def __init__(self, host="127.0.0.1", api_port=7171, opp_policy=None, name="trainee", max_steps=MAX_STEPS, ticks=TICKS):
        self.client = StepClient(host, api_port)
        self.opp_policy = opp_policy or MixedHeuristic()
        self.name, self.max_steps, self.ticks = name, max_steps, ticks
        self.me = self.opp = None
        self.view = self.opp_view = None
        self.steps = 0
        if gym is not None:
            self.observation_space = gym.spaces.Box(-1.0, 1.0, (OBS_DIM,), np.float32)
            self.action_space = gym.spaces.Discrete(N_ACTIONS)

    def _out(self, obs):
        return np.asarray(obs, dtype=np.float32) if np is not None else list(obs)

    def reset(self, seed=None, options=None):
        leave = [x for x in (self.me, self.opp) if x]
        n = next(_episode_ids)
        self.me, self.opp = f"{self.name}-{_NONCE}-{n}", f"{self.name}-opp-{_NONCE}-{n}"
        r = self.client.step({self.me: WAIT, self.opp: WAIT}, ticks=0, leave=leave)
        self.view, self.opp_view = r["bots"][self.me], r["bots"][self.opp]
        self.steps = 0
        if hasattr(self.opp_policy, "reset"):
            self.opp_policy.reset()
        return self._out(self.view["obs"]), {"me": self.me, "opp": self.opp}

    def action_masks(self):
        m = self.view["mask"]
        return np.asarray(m, dtype=bool) if np is not None else list(m)

    def step(self, action):
        a = int(action)
        opp_a = int(self.opp_policy(self.opp_view["obs"], self.opp_view["mask"]))
        before = self.view
        r = self.client.step({self.me: a, self.opp: opp_a}, ticks=self.ticks)
        self.view, self.opp_view = r["bots"][self.me], r["bots"][self.opp]
        self.steps += 1
        v, o = self.view, self.opp_view
        reward = (v["level"] - before["level"]) + (v["total_xp"] - before["total_xp"]) / XP_SCALE
        reward += DUEL_WIN * (v["duel_wins"] - before["duel_wins"]) - DUEL_LOSS * (v["duel_losses"] - before["duel_losses"])
        reward -= KO_PENALTY * (v["kos"] - before["kos"])
        info = {"command": v["command"], "level": v["level"], "opp_level": o["level"], "game_time": r["game_time"]}
        result = None
        if v["level"] >= TARGET_LEVEL or o["level"] >= TARGET_LEVEL:
            # both can cross on the same step: more XP wins
            result = race_result(v, o, both_done=v["level"] >= TARGET_LEVEL and o["level"] >= TARGET_LEVEL)
        truncated = result is None and self.steps >= self.max_steps
        if truncated:
            result = race_result(v, o, both_done=True)
        if result is not None:
            reward += {1: RACE_WIN, 0: -RACE_WIN}.get(result, 0.0)
            info.update(match_result=result, duel_wins=v["duel_wins"], duel_losses=v["duel_losses"], kos=v["kos"],
                        total_xp=v["total_xp"], opp_total_xp=o["total_xp"], steps=self.steps)
        return self._out(v["obs"]), float(reward), result is not None and not truncated, truncated, info

    def close(self):
        leave = [x for x in (self.me, self.opp) if x]
        if leave:
            try:
                self.client.step({}, ticks=0, leave=leave)
            except OSError:
                pass
        self.me = self.opp = None


def race_result(v, o, both_done=False):
    """1 = v won the race, 0 = lost, 2 = tie. One past TARGET_LEVEL wins outright; otherwise total XP decides."""
    if not both_done:
        return 1 if v["level"] >= TARGET_LEVEL else 0
    if v["total_xp"] == o["total_xp"]:
        return 2
    return 1 if v["total_xp"] > o["total_xp"] else 0


# ---------------------------------------------------------------- policies (callables: policy(obs, mask) -> action; optional .reset())

class RandomPolicy:
    """A uniformly random legal action."""

    def __init__(self, seed=None):
        self.rng = random.Random(seed)

    def __call__(self, obs, mask):
        legal = [i for i, ok in enumerate(mask) if ok]
        return self.rng.choice(legal) if legal else WAIT


class HeuristicPolicy:
    """The league's heuristic slot and the baseline MAIN is scored against: farm the nearest mob, weapon-skill when the TP is there,
    rest when hurt, go home when KO'd, take a duel when one is offered and HP is high (it never challenges) and, in a duel, only
    fight the duel; when there is
    nothing to fight, wander through a random exit."""

    def __init__(self, seed=0):
        self.rng = random.Random(seed)

    def __call__(self, obs, mask):
        hp = obs[O["hp"]]
        if mask[HOME]:
            return HOME
        if mask[ACCEPT] and hp > 0.7:
            return ACCEPT
        if obs[O["in_duel"]] == 1:  # the duel swings on its own; a mob fight now would only hand the other player free hits
            return WEAPON_SKILL if mask[WEAPON_SKILL] else WAIT
        if mask[WEAPON_SKILL]:
            return WEAPON_SKILL
        if hp < 0.4 and mask[STOP]:
            return STOP
        if hp < 0.4 and mask[REST]:
            return REST
        if obs[O["resting"]] == 1 and hp < 0.9:
            return WAIT
        if obs[O["has_target"]] == 1:
            return WAIT
        if mask[ATTACK_NEAREST]:
            return ATTACK_NEAREST
        if hp >= 0.9:
            exits = [i for i in range(GO_NORTH, N_ACTIONS) if mask[i]]
            if exits:
                return self.rng.choice(exits)
        if mask[REST]:
            return REST
        return WAIT


class DuelistPolicy(HeuristicPolicy):
    """The farmer, but it also challenges the other player whenever both are healthy and nothing is in a fight: the opponent the
    learner needs to meet duels at all (the plain heuristic never challenges, so a league of farmers never duels)."""

    def __call__(self, obs, mask):
        if mask[CHALLENGE] and obs[O["hp"]] > 0.8 and obs[O["other_player_hp"]] > 0.5 and obs[O["has_target"]] == 0:
            return CHALLENGE
        return super().__call__(obs, mask)


class MixedHeuristic:
    """The league's heuristic slot: each episode it is the farmer or the duelist, at random (seeded)."""

    def __init__(self, seed=0, duel_share=0.5):
        self.rng = random.Random(seed)
        self.duel_share = duel_share
        self.farmer, self.duelist = HeuristicPolicy(seed), DuelistPolicy(seed + 1)
        self.current = self.farmer

    def reset(self):
        self.current = self.duelist if self.rng.random() < self.duel_share else self.farmer

    def __call__(self, obs, mask):
        return self.current(obs, mask)


def play_episodes(env, n, policy):
    """Plays n episodes with policy; returns each episode's final info."""
    out = []
    for _ in range(n):
        obs, _ = env.reset()
        if hasattr(policy, "reset"):
            policy.reset()
        while True:
            obs, _, done, trunc, info = env.step(policy(obs, env.action_masks()))
            if done or trunc:
                out.append(info)
                break
    return out


if __name__ == "__main__":
    ap = argparse.ArgumentParser(description="smoke test: heuristic vs random against a running --training --fast-forward --lockstep server")
    ap.add_argument("--smoke", action="store_true")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--api-port", type=int, default=7171)
    ap.add_argument("--episodes", type=int, default=2)
    ap.add_argument("--max-steps", type=int, default=MAX_STEPS)
    a = ap.parse_args()
    env = GfdRaceEnv(a.host, a.api_port, opp_policy=RandomPolicy(seed=1), name="smoke", max_steps=a.max_steps)
    for info in play_episodes(env, a.episodes, HeuristicPolicy()):
        print(json.dumps(info))
    env.close()
