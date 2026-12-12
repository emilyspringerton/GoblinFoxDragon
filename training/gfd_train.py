#!/usr/bin/env python3
"""GFD league trainer: D2's 3-role PFSP league (DEADWEIGHT_2/training/d2_train.py) on the real GFD server, for the race to level 10.

THREE MaskablePPO models (MAIN / MAIN_EXPLOITER / LEAGUE_EXPLOITER, rl_league.py, unchanged) train one after another against
opponents sampled from the league; every --save-freq generations all three are saved and registered together
(register_generation_snapshot), roles inherit Elo (the Main Exploiter resets every --reset-main-exploiter-every generations), and are
pushed to IDUNA's game-scoped registry (/api/v1/game-checkpoints/gfd).

Servers: each role gets its OWN `mud --training --fast-forward --lockstep` (the same binary as the live server, built by
training/build.sh) on its own ports: an empty world, an in-memory IDUNA, nothing written to var/. The opponent is not a second
process: gfd_env moves both bots in one training step, the opponent's action coming from the sampled league member's policy, or, for
the league's heuristic slot, gfd_env.HeuristicPolicy.

Every generation MAIN is also scored against the heuristic (--eval-episodes races, deterministic): "vs heuristic" in the log is the
number that has to beat the baseline.

  bash build.sh                                                               # builds ../build/gfd-mud
  python3 gfd_train.py --dry-run --generations 2 --episodes 4                 # random policy: league/registry/env wiring, real servers
  python3 gfd_train.py --generations 50 --timesteps 8192 [--registry-url URL] # MaskablePPO (pip install sb3-contrib)
"""
import argparse
import json
import os
import random
import signal
import subprocess
import sys
import time
import urllib.request

import gfd_env
import gfd_export
from rl_league import (ALL_ROLES, register_generation_snapshot, HEURISTIC_ID, LeagueManager, LeagueRole, sample_for_league_exploiter,
                       sample_for_main, sample_for_main_exploiter, should_reset_main_exploiter, DEFAULT_STRUGGLE_WINDOW)
import rl_registry

try:  # optional heavy deps
    from sb3_contrib import MaskablePPO
except ImportError:
    MaskablePPO = None

DEFAULT_ENT_COEF = 0.01  # BRAWLPIT commit 055beb8: SB3's default 0 collapsed the policy; always explicit.
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
DEFAULT_SERVER = os.path.join(REPO, "build", "gfd-mud")
_procs = []


def spawn_server(binary, port, api_port, log_dir, timeout=30.0):
    """Starts a --training --fast-forward --lockstep server (cwd = the repo: it reads data/) and waits for its API port. Its output
    goes to log_dir/server_<api_port>.log."""
    log = open(os.path.join(log_dir, f"server_{api_port}.log"), "wb")
    p = subprocess.Popen([binary, "--training", "--fast-forward", "--lockstep", "--port", str(port), "--api-port", str(api_port)],
                         cwd=REPO, stdout=log, stderr=subprocess.STDOUT)
    log.close()
    _procs.append(p)
    deadline = time.time() + timeout
    while time.time() < deadline:
        if p.poll() is not None:
            raise RuntimeError(f"{binary} exited (rc={p.returncode}); ports {port}/{api_port} in use?")
        try:
            urllib.request.urlopen(f"http://127.0.0.1:{api_port}/api/world-events", timeout=1).close()
            return p
        except OSError:
            time.sleep(0.2)
    raise RuntimeError(f"{binary} did not answer on :{api_port} within {timeout}s")


def cleanup_servers():
    for p in _procs:  # exact PIDs we spawned only -- never pkill by name
        if p.poll() is None:
            p.terminate()
    for p in _procs:
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            p.kill()
    _procs.clear()


def model_policy(model, deterministic=True):
    import numpy as np
    return lambda obs, mask: int(model.predict(np.asarray(obs, dtype=np.float32), action_masks=np.asarray(mask, dtype=bool),
                                               deterministic=deterministic)[0])


def load_policy(path, deterministic=False):
    """policy(obs, mask)->action for a saved checkpoint; the heuristic when there is none (the league's heuristic slot / dry run)."""
    if path and MaskablePPO is not None and os.path.exists(path) and not path.endswith(".json"):
        return model_policy(MaskablePPO.load(path, device="cpu"), deterministic)
    return gfd_env.MixedHeuristic(seed=random.randrange(1 << 30))


def pick_opponent(role, league, local_wl, recent_vs_main, rng=None):
    """Adapter over the ported rl_league sampling -> (checkpoint_path|None, member_id|None)."""
    paths = {m.id: m.path for m in league.all_members()}
    if role == LeagueRole.MAIN_EXPLOITER:
        pid = sample_for_main_exploiter(league, local_wl, recent_vs_main, rng=rng)
    elif role == LeagueRole.LEAGUE_EXPLOITER:
        pid = sample_for_league_exploiter(league, local_wl, rng=rng)
    else:
        pid = sample_for_main(league, local_wl, rng=rng)
    if pid is None or pid == HEURISTIC_ID or pid not in paths:
        return None, None
    return paths[pid], pid


def run_role(role, api_port, model, opp_policy, budget, dry, seed, max_steps):
    """Trains (or, dry, plays a random policy) one role for a budget; returns the finished races' results (1 win / 0 loss / 2 tie)."""
    env = gfd_env.GfdRaceEnv(api_port=api_port, opp_policy=opp_policy, name=f"g-{role.value}"[:12], max_steps=max_steps)
    results = []
    try:
        if dry:
            results = [i["match_result"] for i in gfd_env.play_episodes(env, budget, gfd_env.RandomPolicy(seed=seed))]
        else:
            from stable_baselines3.common.callbacks import BaseCallback

            class Rec(BaseCallback):
                def _on_step(self):
                    for i, d in enumerate(self.locals.get("dones", [])):
                        if d:
                            results.append(self.locals["infos"][i].get("match_result", 2))
                    return True

            model.set_env(env)
            model.learn(total_timesteps=budget, callback=Rec(), reset_num_timesteps=False)
    finally:
        env.close()
    return results


def score_vs_heuristic(api_port, policy, episodes, max_steps):
    """MAIN's win rate (tie = half) racing the heuristic."""
    env = gfd_env.GfdRaceEnv(api_port=api_port, opp_policy=gfd_env.HeuristicPolicy(), name="g-eval", max_steps=max_steps)
    try:
        infos = gfd_env.play_episodes(env, episodes, policy)
    finally:
        env.close()
    return sum({1: 1.0, 2: 0.5}.get(i["match_result"], 0.0) for i in infos) / max(1, len(infos)), infos


def fresh_model(env, ent_coef, seed):
    return MaskablePPO("MlpPolicy", env, ent_coef=ent_coef, n_steps=1024, batch_size=256, verbose=0, device="cpu", seed=seed)


def resume_from_registry(registry, league, ckpt_dir, models, dry):
    """Warm-start each role from its NEWEST registry checkpoint. Registry trouble never kills training: any failure prints and that
    role starts fresh. Returns the newest generation found."""
    paths, gens = {}, []
    for role in ALL_ROLES:
        try:
            recs = registry.list(role.value)
            if not recs:
                continue
            rec = max(recs, key=lambda r: r["generation"])
            dest = os.path.join(ckpt_dir, f"resume_{role.value}_g{rec['generation']}." + ("json" if dry else "zip"))
            registry.download(rec, dest)
            if not dry:
                models[role] = MaskablePPO.load(dest, device="cpu")
        except Exception as e:
            print(f"resume: {role.value}: could not resume from the registry ({e}); starting this role fresh", flush=True)
            continue
        paths[role] = dest
        gens.append(rec["generation"])
        print(f"resume: {role.value} <- registry id={rec.get('id')} gen={rec['generation']} elo={rec.get('elo')}", flush=True)
    if len(paths) == len(ALL_ROLES):
        register_generation_snapshot(league, max(gens), paths)
    if not paths:
        print("resume: nothing in the registry yet -- starting a fresh league", flush=True)
    return max(gens) if gens else 0


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--dry-run", action="store_true", help="random policy; no sb3 needed")
    ap.add_argument("--server-bin", default=DEFAULT_SERVER)
    ap.add_argument("--base-port", type=int, default=7400, help="role i uses MUD port base+2i and API port base+2i+1")
    ap.add_argument("--league-dir", default="league_data")
    ap.add_argument("--generations", type=int, default=3)
    ap.add_argument("--save-freq", type=int, default=1, help="register a 3-role snapshot every N generations")
    ap.add_argument("--timesteps", type=int, default=8192, help="PPO timesteps (env steps) per role per generation")
    ap.add_argument("--episodes", type=int, default=4, help="dry-run races per role per generation")
    ap.add_argument("--eval-episodes", type=int, default=6, help="races of MAIN vs the heuristic per generation")
    ap.add_argument("--max-steps", type=int, default=gfd_env.MAX_STEPS, help="env steps before a race times out")
    ap.add_argument("--ent-coef", type=float, default=DEFAULT_ENT_COEF)
    ap.add_argument("--reset-main-exploiter-every", type=int, default=5)
    ap.add_argument("--registry-url", help="IDUNA base URL; omit for local-only")
    ap.add_argument("--agent-secret", default=os.environ.get("IDUNA_AGENT_SECRET"))
    ap.add_argument("--source-location", default="local")
    ap.add_argument("--resume-from-registry", action="store_true")
    ap.add_argument("--seed", type=int, default=0)
    a = ap.parse_args(argv)

    if not a.dry_run and MaskablePPO is None:
        raise SystemExit("sb3-contrib not installed: pip install sb3-contrib gymnasium (or use --dry-run)")
    if not os.path.exists(a.server_bin):
        raise SystemExit(f"{a.server_bin} not found: run training/build.sh first")
    rng = random.Random(a.seed)
    os.makedirs(a.league_dir, exist_ok=True)
    league = LeagueManager(a.league_dir)
    registry = rl_registry.make_registry(a.registry_url, a.agent_secret, os.path.join(a.league_dir, "registry_local"))
    ckpt_dir = os.path.join(a.league_dir, "checkpoints")
    os.makedirs(ckpt_dir, exist_ok=True)
    api = {}
    for i, role in enumerate(ALL_ROLES):
        api[role] = a.base_port + 2 * i + 1
        spawn_server(a.server_bin, a.base_port + 2 * i, api[role], a.league_dir)
    signal.signal(signal.SIGTERM, lambda *_: (cleanup_servers(), sys.exit(1)))

    models = {r: None for r in ALL_ROLES}
    local_wl = {r: {} for r in ALL_ROLES}
    recent_vs_main = []
    history = []
    resumed_gen = resume_from_registry(registry, league, ckpt_dir, models, a.dry_run) if a.resume_from_registry else 0
    start_gen = max(1 + max([m.generation for m in league.all_members()] or [0]), resumed_gen + 1)
    try:
        for gen in range(start_gen, start_gen + a.generations):
            reset_roles = set()
            for ri, role in enumerate(ALL_ROLES):
                if role == LeagueRole.MAIN_EXPLOITER and should_reset_main_exploiter(gen, a.reset_main_exploiter_every):
                    models[role] = None
                    reset_roles.add(role)
                opp_path, opp_id = pick_opponent(role, league, local_wl[role], recent_vs_main, rng)
                opp_policy = load_policy(opp_path)
                if not a.dry_run and models[role] is None:
                    models[role] = fresh_model(gfd_env.GfdRaceEnv(api_port=api[role], max_steps=a.max_steps), a.ent_coef, a.seed + ri)
                budget = a.episodes if a.dry_run else a.timesteps
                results = run_role(role, api[role], models[role], opp_policy, budget, a.dry_run, a.seed * 1000 + gen * 10 + ri, a.max_steps)
                me = league.latest_by_role(role)
                if opp_id:
                    w = sum(1 for r in results if r == 1)
                    l = sum(1 for r in results if r == 0)
                    ow, ol = local_wl[role].get(opp_id, (0, 0))
                    local_wl[role][opp_id] = (ow + w, ol + l)
                    if me is not None:
                        for r in results:
                            league.record_match_result(me.id, opp_id, {1: 1.0, 0: 0.0}.get(r, 0.5))
                    if role == LeagueRole.MAIN_EXPLOITER and opp_id == (league.latest_by_role(LeagueRole.MAIN) or me).id:
                        recent_vs_main = (recent_vs_main + [1 if r == 1 else 0 for r in results])[-DEFAULT_STRUGGLE_WINDOW:]
                wins = sum(1 for r in results if r == 1)
                print(f"gen {gen} {role.value:17s} vs {opp_id or 'heuristic':>28s}: {wins}/{len(results)} races won", flush=True)
            pol = gfd_env.RandomPolicy(seed=gen) if a.dry_run else model_policy(models[LeagueRole.MAIN])
            h, infos = score_vs_heuristic(api[LeagueRole.MAIN], pol, a.eval_episodes, a.max_steps)
            lv = sum(i["level"] for i in infos) / max(1, len(infos))
            history.append({"gen": gen, "vs_heuristic": h, "mean_level": lv,
                            "duel_wins": sum(i["duel_wins"] for i in infos), "duel_losses": sum(i["duel_losses"] for i in infos)})
            print(f"gen {gen} MAIN vs heuristic {h:.2f} (mean level {lv:.1f}, duels {history[-1]['duel_wins']}-{history[-1]['duel_losses']})",
                  flush=True)
            if (gen - start_gen + 1) % a.save_freq == 0:
                paths, weights = {}, {}
                for role in ALL_ROLES:
                    p = os.path.join(ckpt_dir, f"{role.value}_g{gen}." + ("json" if a.dry_run else "zip"))
                    if a.dry_run:
                        with open(p, "w") as f:
                            json.dump({"dry_run": True, "role": role.value, "generation": gen}, f)
                    else:
                        models[role].save(p)
                        # the live server's league bots act with this (apps2/mud/league_bots.go); a failed export only loses the bots' copy
                        try:
                            weights[role] = p[:-4] + ".bin"
                            gfd_export.export_weights(models[role], weights[role])
                        except Exception as e:
                            weights.pop(role, None)
                            print(f"gen {gen}: weights export FAILED for {role.value} ({e})", flush=True)
                    paths[role] = p
                members = register_generation_snapshot(league, gen, paths, reset_roles=reset_roles)
                for role, m in members.items():
                    try:
                        registry.push(role.value, gen, league.get_elo(m.id), a.source_location, paths[role],
                                      weights_path=weights.get(role))
                    except Exception as e:  # never lose a training run to a registry hiccup: the checkpoint is safe on disk
                        print(f"gen {gen}: registry push FAILED for {role.value} ({e}); checkpoint kept at {paths[role]}", flush=True)
                print(f"gen {gen}: registered snapshot ({', '.join(f'{r.value}={league.get_elo(m.id):.0f}' for r, m in members.items())})",
                      flush=True)
    finally:
        cleanup_servers()
    with open(os.path.join(a.league_dir, "history.json"), "w") as f:
        json.dump(history, f, indent=1)
    return league, history


if __name__ == "__main__":
    main()
