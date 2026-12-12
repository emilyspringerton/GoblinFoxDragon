"""gfd_env against a real --training --fast-forward --lockstep server (training/build.sh). Skipped when the server is not built.
stdlib only: the env's client and policies need neither gymnasium nor numpy."""
import os
import socket
import unittest

import gfd_env
import gfd_train


def _free_port_pair():
    for base in range(47600, 47900, 2):
        ok = True
        for p in (base, base + 1):
            with socket.socket() as s:
                try:
                    s.bind(("127.0.0.1", p))
                except OSError:
                    ok = False
        if ok:
            return base
    raise RuntimeError("no free port pair")


@unittest.skipUnless(os.path.exists(gfd_train.DEFAULT_SERVER), "run training/build.sh first")
class GfdEnvTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import tempfile
        cls.logs = tempfile.mkdtemp()
        base = _free_port_pair()
        cls.api = base + 1
        gfd_train.spawn_server(gfd_train.DEFAULT_SERVER, base, cls.api, cls.logs)

    @classmethod
    def tearDownClass(cls):
        gfd_train.cleanup_servers()

    def test_spec_and_fresh_characters(self):
        env = gfd_env.GfdRaceEnv(api_port=self.api, name="t-spec")
        obs, info = env.reset()
        self.assertEqual(len(obs), gfd_env.OBS_DIM)
        self.assertEqual(len(env.action_masks()), gfd_env.N_ACTIONS)
        self.assertEqual(env.view["level"], 1)
        self.assertEqual(env.view["total_xp"], 0)
        first = env.me
        env.reset()
        self.assertNotEqual(env.me, first, "an episode must never reuse a character")
        self.assertEqual(env.view["level"], 1)
        env.close()

    def test_heuristic_beats_random(self):
        env = gfd_env.GfdRaceEnv(api_port=self.api, opp_policy=gfd_env.RandomPolicy(seed=3), name="t-race", max_steps=1500)
        infos = gfd_env.play_episodes(env, 3, gfd_env.HeuristicPolicy(seed=1))
        env.close()
        self.assertTrue(all(i["match_result"] in (0, 1, 2) for i in infos))
        self.assertGreaterEqual(sum(1 for i in infos if i["match_result"] == 1), 2, infos)
        self.assertTrue(any(i["level"] > 1 for i in infos))

    def test_masked_policy_only_sends_legal_actions(self):
        env = gfd_env.GfdRaceEnv(api_port=self.api, name="t-mask", max_steps=50)
        pol = gfd_env.RandomPolicy(seed=9)
        env.reset()
        for _ in range(50):
            mask = env.action_masks()
            a = pol(env.view["obs"], mask)
            self.assertTrue(mask[a])
            _, _, done, trunc, _ = env.step(a)
            if done or trunc:
                break
        env.close()

    def test_race_result(self):
        v = {"level": 10, "total_xp": 100}
        o = {"level": 9, "total_xp": 200}
        self.assertEqual(gfd_env.race_result(v, o), 1)
        self.assertEqual(gfd_env.race_result(o, v), 0)
        self.assertEqual(gfd_env.race_result(v, o, both_done=True), 0)
        self.assertEqual(gfd_env.race_result(v, dict(v), both_done=True), 2)


def _state(**kv):
    obs = [0.0] * gfd_env.OBS_DIM
    obs[gfd_env.O["hp"]] = 1.0
    for k, v in kv.items():
        obs[gfd_env.O[k]] = v
    return obs


def _mask(*legal):
    m = [False] * gfd_env.N_ACTIONS
    for a in legal:
        m[a] = True
    return m


class PolicyTest(unittest.TestCase):
    """The scripted opponents, on hand-built observations (no server)."""

    def test_heuristic_only_fights_the_duel_it_is_in(self):
        h = gfd_env.HeuristicPolicy()
        legal = _mask(gfd_env.WAIT, gfd_env.ATTACK_NEAREST, gfd_env.REST)
        self.assertEqual(h(_state(in_duel=1, mobs_in_zone=1), legal), gfd_env.WAIT)
        self.assertEqual(h(_state(in_duel=1), _mask(gfd_env.WAIT, gfd_env.WEAPON_SKILL)), gfd_env.WEAPON_SKILL)
        self.assertEqual(h(_state(mobs_in_zone=1), legal), gfd_env.ATTACK_NEAREST)

    def test_heuristic_never_challenges(self):
        legal = _mask(gfd_env.WAIT, gfd_env.CHALLENGE)
        self.assertNotEqual(gfd_env.HeuristicPolicy()(_state(other_player_hp=1.0), legal), gfd_env.CHALLENGE)

    def test_duelist_challenges_only_when_both_are_healthy_and_free(self):
        d = gfd_env.DuelistPolicy()
        legal = _mask(gfd_env.WAIT, gfd_env.CHALLENGE, gfd_env.ATTACK_NEAREST)
        self.assertEqual(d(_state(other_player_hp=1.0), legal), gfd_env.CHALLENGE)
        self.assertNotEqual(d(_state(hp=0.5, other_player_hp=1.0), legal), gfd_env.CHALLENGE)
        self.assertNotEqual(d(_state(other_player_hp=0.3), legal), gfd_env.CHALLENGE)
        self.assertNotEqual(d(_state(other_player_hp=1.0, has_target=1), legal), gfd_env.CHALLENGE)

    def test_mixed_heuristic_is_seeded_and_uses_both(self):
        picks = []
        for seed in (1, 1):
            m = gfd_env.MixedHeuristic(seed=seed)
            run = []
            for _ in range(40):
                m.reset()
                run.append(type(m.current).__name__)
            picks.append(run)
        self.assertEqual(picks[0], picks[1])
        self.assertEqual(set(picks[0]), {"HeuristicPolicy", "DuelistPolicy"})


if __name__ == "__main__":
    unittest.main()
