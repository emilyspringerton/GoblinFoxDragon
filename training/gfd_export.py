#!/usr/bin/env python3
"""MaskablePPO checkpoint -> BPMW v1 weights blob: the file the live GFD server's league bots act with (apps2/mud/league_bots.go).

The same byte format as D2's d2_export.py and BRAWLPIT's export_policy_weights.py: "BPMW", u32 version 1, u32 layer count, then per
layer (u32 in, u32 out, u8 act: 1 tanh / 0 linear), then per layer the weights (out x in, row-major, f32 LE) and the bias (out, f32 LE).
Only the actor is exported (mlp_extractor.policy_net then action_net); the value net is not needed to act.

  python3 gfd_export.py CHECKPOINT.zip OUT.bin [--fixture OUT.json]   # --fixture: obs, masks and torch's greedy masked actions,
                                                                      # for the Go side's test (apps2/mud/testdata)"""
import json
import random
import struct
import sys


def actor_layers(model):
    import torch.nn as nn
    mods = list(model.policy.mlp_extractor.policy_net)
    layers = []
    for i, m in enumerate(mods):
        if isinstance(m, nn.Linear):
            act = 1 if i + 1 < len(mods) and isinstance(mods[i + 1], nn.Tanh) else 0
            if act == 0 and i + 1 < len(mods):
                raise ValueError(f"unsupported activation {type(mods[i + 1]).__name__}")
            layers.append((m, act))
    layers.append((model.policy.action_net, 0))
    return layers


def export_weights(model, path):
    layers = actor_layers(model)
    out = bytearray(b"BPMW" + struct.pack("<II", 1, len(layers)))
    for lin, act in layers:
        out += struct.pack("<IIB", lin.in_features, lin.out_features, act)
    for lin, _ in layers:
        w = lin.weight.detach().cpu().float().numpy()
        b = lin.bias.detach().cpu().float().numpy()
        out += w.astype("<f4").tobytes(order="C") + b.astype("<f4").tobytes()
    with open(path, "wb") as f:
        f.write(out)
    return bytes(out)


def fixture(model, n=64, seed=1):
    """random observations and masks, with the action torch picks greedily under the mask"""
    import numpy as np
    rng = random.Random(seed)
    obs_dim = model.observation_space.shape[0]
    n_act = model.action_space.n
    cases = []
    for _ in range(n):
        obs = [round(rng.random(), 4) for _ in range(obs_dim)]
        mask = [rng.random() < 0.6 for _ in range(n_act)]
        mask[0] = True
        a, _ = model.predict(np.array(obs, dtype=np.float32), action_masks=np.array(mask), deterministic=True)
        cases.append({"obs": obs, "mask": mask, "action": int(a)})
    return cases


if __name__ == "__main__":
    from sb3_contrib import MaskablePPO
    m = MaskablePPO.load(sys.argv[1], device="cpu")
    blob = export_weights(m, sys.argv[2])
    print(f"wrote {len(blob)} bytes")
    if "--fixture" in sys.argv:
        out = sys.argv[sys.argv.index("--fixture") + 1]
        with open(out, "w") as f:
            json.dump(fixture(m), f)
        print(f"wrote {out}")
