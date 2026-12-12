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


if __name__ == "__main__":
    unittest.main()
