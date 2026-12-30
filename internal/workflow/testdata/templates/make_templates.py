"""Writes our own template workflows, in ComfyUI's UI format, for #105.
Run: python3 -I make_templates.py . (from this folder). Each workflow gets a .json; the
expected lists are written by hand beside them."""
import json, sys, uuid

out = sys.argv[1]
HF = "https://huggingface.co"

class G:
    def __init__(self):
        self.nodes, self.links, self.models, self.subgraphs = [], [], [], []
        self.n = 0
        self.l = 0
    def node(self, typ, widgets, mode=0, models=None, title=None, ins=(), outs=()):
        self.n += 1
        props = {"Node name for S&R": typ}
        if models:
            props["models"] = models
        nd = {"id": self.n, "type": typ, "pos": [100 + 300 * (self.n % 5), 100 + 200 * (self.n // 5)],
              "size": [315, 98], "flags": {}, "order": self.n - 1, "mode": mode,
              "inputs": [{"name": i, "type": i.upper(), "link": None} for i in ins],
              "outputs": [{"name": o, "type": o.upper(), "links": []} for o in outs],
              "properties": props, "widgets_values": widgets}
        if title:
            nd["title"] = title
        self.nodes.append(nd)
        return nd
    def link(self, a, ai, b, bi):
        self.l += 1
        t = a["outputs"][ai]["type"]
        a["outputs"][ai]["links"].append(self.l)
        b["inputs"][bi]["link"] = self.l
        self.links.append([self.l, a["id"], ai, b["id"], bi, t])
    def doc(self, name):
        d = {"id": str(uuid.uuid5(uuid.NAMESPACE_URL, "modelgrimoire/" + name)), "revision": 0,
             "last_node_id": self.n, "last_link_id": self.l, "nodes": self.nodes, "links": self.links,
             "groups": [], "config": {}, "extra": {"ds": {"scale": 1, "offset": [0, 0]}}, "version": 0.4}
        if self.subgraphs:
            d["definitions"] = {"subgraphs": self.subgraphs}
        if self.models:
            d["models"] = self.models
        return d

def m(name, directory, url=None):
    x = {"name": name, "directory": directory}
    if url:
        x["url"] = url
    return x

def sampler(g, model_from, clip_from, vae_from, latent=None, text="a lighthouse at dusk, oil painting"):
    pos = g.node("CLIPTextEncode", [text], ins=["clip"], outs=["CONDITIONING"])
    neg = g.node("CLIPTextEncode", ["blurry, embedding:easynegative"], ins=["clip"], outs=["CONDITIONING"])
    lat = latent or g.node("EmptyLatentImage", [1024, 1024, 1], outs=["LATENT"])
    ks = g.node("KSampler", [156680208700286, "randomize", 20, 7, "euler", "normal", 1],
                ins=["model", "positive", "negative", "latent_image"], outs=["LATENT"])
    dec = g.node("VAEDecode", [], ins=["samples", "vae"], outs=["IMAGE"])
    save = g.node("SaveImage", ["ComfyUI"], ins=["images"])
    g.link(clip_from[0], clip_from[1], pos, 0)
    g.link(clip_from[0], clip_from[1], neg, 0)
    g.link(model_from[0], model_from[1], ks, 0)
    g.link(pos, 0, ks, 1)
    g.link(neg, 0, ks, 2)
    g.link(lat, 0, ks, 3)
    g.link(ks, 0, dec, 0)
    g.link(vae_from[0], vae_from[1], dec, 1)
    g.link(dec, 0, save, 0)
    return ks

def ckpt(g, name, url):
    return g.node("CheckpointLoaderSimple", [name], models=[m(name, "checkpoints", url)], outs=["MODEL", "CLIP", "VAE"])

def write(name, g):
    with open(f"{out}/{name}.json", "w") as f:
        json.dump(g.doc(name), f, indent=2)
        f.write("\n")

SD15 = ("v1-5-pruned-emaonly-fp16.safetensors", HF + "/Comfy-Org/stable-diffusion-v1-5-archive/resolve/main/v1-5-pruned-emaonly-fp16.safetensors")
SDXL = ("sd_xl_base_1.0.safetensors", HF + "/stabilityai/stable-diffusion-xl-base-1.0/resolve/main/sd_xl_base_1.0.safetensors")
REFINER = ("sd_xl_refiner_1.0.safetensors", HF + "/stabilityai/stable-diffusion-xl-refiner-1.0/resolve/main/sd_xl_refiner_1.0.safetensors")

# SD 1.5 text to image
g = G(); c = ckpt(g, *SD15); sampler(g, (c, 0), (c, 1), (c, 2)); g.models = [m(SD15[0], "checkpoints", SD15[1])]
write("sd15_text_to_image", g)

# SDXL text to image, with the refiner
g = G(); c = ckpt(g, *SDXL); r = ckpt(g, *REFINER); sampler(g, (c, 0), (c, 1), (c, 2))
g.models = [m(SDXL[0], "checkpoints", SDXL[1]), m(REFINER[0], "checkpoints", REFINER[1])]
write("sdxl_text_to_image", g)

# Image to image
g = G(); c = ckpt(g, *SD15)
img = g.node("LoadImage", ["example.png", "image"], outs=["IMAGE", "MASK"])
enc = g.node("VAEEncode", [], ins=["pixels", "vae"], outs=["LATENT"])
g.link(img, 0, enc, 0); g.link(c, 2, enc, 1)
sampler(g, (c, 0), (c, 1), (c, 2), latent=enc)
write("image_to_image", g)

# Inpainting
INP = ("512-inpainting-ema.safetensors", HF + "/stabilityai/stable-diffusion-2-inpainting/resolve/main/512-inpainting-ema.safetensors")
g = G(); c = ckpt(g, *INP)
img = g.node("LoadImage", ["yosemite_inpaint_example.png", "image"], outs=["IMAGE", "MASK"])
enc = g.node("VAEEncodeForInpaint", [6], ins=["pixels", "vae", "mask"], outs=["LATENT"])
g.link(img, 0, enc, 0); g.link(c, 2, enc, 1); g.link(img, 1, enc, 2)
sampler(g, (c, 0), (c, 1), (c, 2), latent=enc)
g.models = [m(INP[0], "checkpoints", INP[1])]
write("inpainting", g)

# LoRA: two LoRAs on SDXL, one in a folder
g = G(); c = ckpt(g, *SDXL)
l1 = g.node("LoraLoader", ["SDXL\\add-detail-xl.safetensors", 1, 1], ins=["model", "clip"], outs=["MODEL", "CLIP"])
l2 = g.node("LoraLoader", ["pixel-art-xl.safetensors", 0.8, 0.8], ins=["model", "clip"], outs=["MODEL", "CLIP"],
            models=[m("pixel-art-xl.safetensors", "loras", HF + "/nerijs/pixel-art-xl/resolve/main/pixel-art-xl.safetensors")])
g.link(c, 0, l1, 0); g.link(c, 1, l1, 1); g.link(l1, 0, l2, 0); g.link(l1, 1, l2, 1)
sampler(g, (l2, 0), (l2, 1), (c, 2))
write("lora", g)

# ControlNet
CN = ("control_v11p_sd15_canny_fp16.safetensors", HF + "/comfyanonymous/ControlNet-v1-1_fp16_safetensors/resolve/main/control_v11p_sd15_canny_fp16.safetensors")
g = G(); c = ckpt(g, *SD15)
cn = g.node("ControlNetLoader", [CN[0]], models=[m(CN[0], "controlnet", CN[1])], outs=["CONTROL_NET"])
img = g.node("LoadImage", ["input_scribble_example.png", "image"], outs=["IMAGE", "MASK"])
apply_ = g.node("ControlNetApplyAdvanced", [1, 0, 1], ins=["positive", "negative", "control_net", "image"], outs=["POSITIVE", "NEGATIVE"])
g.link(cn, 0, apply_, 2); g.link(img, 0, apply_, 3)
sampler(g, (c, 0), (c, 1), (c, 2))
write("controlnet", g)

# Upscaling with a model
UP = ("RealESRGAN_x4plus.pth", "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.1.0/RealESRGAN_x4plus.pth")
g = G()
img = g.node("LoadImage", ["example.png", "image"], outs=["IMAGE", "MASK"])
up = g.node("UpscaleModelLoader", [UP[0]], models=[m(UP[0], "upscale_models", UP[1])], outs=["UPSCALE_MODEL"])
do = g.node("ImageUpscaleWithModel", [], ins=["upscale_model", "image"], outs=["IMAGE"])
save = g.node("SaveImage", ["ComfyUI"], ins=["images"])
g.link(up, 0, do, 0); g.link(img, 0, do, 1); g.link(do, 0, save, 0)
write("upscaling", g)

# Flux
FLUX = ("flux1-dev.safetensors", HF + "/black-forest-labs/FLUX.1-dev/resolve/main/flux1-dev.safetensors")
CLIPL = ("clip_l.safetensors", HF + "/comfyanonymous/flux_text_encoders/resolve/main/clip_l.safetensors")
T5 = ("t5xxl_fp16.safetensors", HF + "/comfyanonymous/flux_text_encoders/resolve/main/t5xxl_fp16.safetensors")
AE = ("ae.safetensors", HF + "/black-forest-labs/FLUX.1-dev/resolve/main/ae.safetensors")
g = G()
u = g.node("UNETLoader", [FLUX[0], "default"], outs=["MODEL"])
cl = g.node("DualCLIPLoader", [CLIPL[0], T5[0], "flux", "default"], outs=["CLIP"])
v = g.node("VAELoader", [AE[0]], outs=["VAE"])
sampler(g, (u, 0), (cl, 0), (v, 0))
g.models = [m(FLUX[0], "diffusion_models", FLUX[1]), m(CLIPL[0], "text_encoders", CLIPL[1]), m(T5[0], "text_encoders", T5[1]), m(AE[0], "vae", AE[1])]
write("flux", g)

# SD3.5
SD3 = ("sd3.5_medium.safetensors", HF + "/stabilityai/stable-diffusion-3.5-medium/resolve/main/sd3.5_medium.safetensors")
CLIPG = ("clip_g.safetensors", None)
T5FP8 = ("t5xxl_fp8_e4m3fn_scaled.safetensors", HF + "/comfyanonymous/flux_text_encoders/resolve/main/t5xxl_fp8_e4m3fn_scaled.safetensors")
g = G(); c = ckpt(g, *SD3)
tc = g.node("TripleCLIPLoader", [CLIPG[0], CLIPL[0], T5FP8[0]], outs=["CLIP"])
sampler(g, (c, 0), (tc, 0), (c, 2))
g.models = [m(SD3[0], "checkpoints", SD3[1]), m(CLIPL[0], "text_encoders", CLIPL[1]), m(T5FP8[0], "text_encoders", T5FP8[1])]
write("sd3", g)

# Video: Wan 2.1 text to video (its workflow, not a video file)
WAN = ("wan2.1_t2v_1.3B_fp16.safetensors", HF + "/Comfy-Org/Wan_2.1_ComfyUI_repackaged/resolve/main/split_files/diffusion_models/wan2.1_t2v_1.3B_fp16.safetensors")
UMT5 = ("umt5_xxl_fp8_e4m3fn_scaled.safetensors", HF + "/Comfy-Org/Wan_2.1_ComfyUI_repackaged/resolve/main/split_files/text_encoders/umt5_xxl_fp8_e4m3fn_scaled.safetensors")
WVAE = ("wan_2.1_vae.safetensors", HF + "/Comfy-Org/Wan_2.1_ComfyUI_repackaged/resolve/main/split_files/vae/wan_2.1_vae.safetensors")
g = G()
u = g.node("UNETLoader", [WAN[0], "default"], outs=["MODEL"])
cl = g.node("CLIPLoader", [UMT5[0], "wan", "default"], outs=["CLIP"])
v = g.node("VAELoader", [WVAE[0]], outs=["VAE"])
lat = g.node("EmptyHunyuanLatentVideo", [832, 480, 33, 1], outs=["LATENT"])
sampler(g, (u, 0), (cl, 0), (v, 0), latent=lat)
g.nodes[-1]["type"] = "SaveAnimatedWEBP"; g.nodes[-1]["widgets_values"] = ["ComfyUI", 16, False, 90, "default"]
g.models = [m(WAN[0], "diffusion_models", WAN[1]), m(UMT5[0], "text_encoders", UMT5[1]), m(WVAE[0], "vae", WVAE[1])]
write("video_wan", g)

# With a subgraph: Flux's loaders in a subgraph, used once
g = G()
sid = str(uuid.uuid5(uuid.NAMESPACE_URL, "modelgrimoire/flux-loaders"))
sub = G()
sub.node("UNETLoader", [FLUX[0], "default"], outs=["MODEL"], models=[m(FLUX[0], "diffusion_models", FLUX[1])])
sub.node("DualCLIPLoader", [CLIPL[0], T5[0], "flux", "default"], outs=["CLIP"])
sub.node("VAELoader", [AE[0]], outs=["VAE"])
g.subgraphs = [{"id": sid, "version": 1, "name": "Flux loaders", "state": {}, "revision": 0, "config": {},
               "inputNode": {"id": -10, "bounding": [0, 0, 120, 60]}, "outputNode": {"id": -20, "bounding": [0, 0, 120, 60]},
               "inputs": [], "outputs": [], "widgets": [], "nodes": sub.nodes, "links": [], "groups": []}]
loaders = g.node(sid, [], outs=["MODEL", "CLIP", "VAE"], title="Flux loaders")
sampler(g, (loaders, 0), (loaders, 1), (loaders, 2))
write("with_subgraph", g)

# With a bypassed node: a LoRA switched off
g = G(); c = ckpt(g, *SDXL)
l = g.node("LoraLoader", ["SDXL\\add-detail-xl.safetensors", 1, 1], mode=4, ins=["model", "clip"], outs=["MODEL", "CLIP"])
off = g.node("LoraLoader", ["muted-style.safetensors", 1, 1], mode=2, ins=["model", "clip"], outs=["MODEL", "CLIP"])
g.link(c, 0, l, 0); g.link(c, 1, l, 1)
sampler(g, (l, 0), (l, 1), (c, 2))
write("with_bypassed_node", g)
