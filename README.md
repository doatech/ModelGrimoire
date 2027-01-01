# Model Grimoire

A model manager for ComfyUI and Forge. It downloads image and video checkpoints and LoRAs into the
folder they belong in, and shows you the ones you already have. It knows image models like Krea 2
and MOSS-Image, video models like MiniMax H3, MAGI-2, LTX-2.5 and Wan 2.2, and the ones before
them. Free, for Windows and Linux.

![The library: image and video models and LoRAs as pictures, with a pasted Hugging Face link ready to download into loras / MiniMax-H3](docs/img/app.webp)

The sample pictures are by the models' creators: [picture credits](docs/picture-credits.md).

## What it does

- **Downloads.** Paste a Civitai, Hugging Face or ModelScope link and it works out the folder. It
  reads the file's header to tell a Krea 2 LoRA from a MOSS-Image one, and asks you if it can't.
- **Resumes.** If a 20 GB model stops at 40%, it carries on from there, even after a restart.
- **Workflows.** Drop in a picture made with ComfyUI, Forge or A1111 to see which of its models
  you don't have.
- **Tidy up.** Finds duplicates, missing files and newer versions. Nothing changes until you apply
  the plan, and deleted models go to the Recycle Bin.
- **Private.** It runs on your PC and sends no usage data.

<p>
  <img src="docs/img/download.webp" height="400" alt="MiniMax H3, 19.5 GB, downloading at 137 MB/s, 40% done">
  <img src="docs/img/tidy.webp" height="400" alt="A plan that links two duplicates and frees 5.16 GB, waiting to be applied">
</p>

## Install

**Windows 10 or 11:** [download the zip](https://github.com/doatech/ModelGrimoire/releases/latest/download/ModelGrimoire-portable.zip),
unzip it into its own folder and run `ModelGrimoire.exe`. Updates install from Settings › About.

> [!NOTE]
> The app isn't signed, so Windows may say "Windows protected your PC" the first time. Choose
> **More info**, then **Run anyway**.

**Linux:** [download the archive](https://github.com/doatech/ModelGrimoire/releases/latest/download/ModelGrimoire-linux-amd64.tar.gz).
It runs in your browser, on your own machine or a GPU server: [how to set it up](docs/install.md#linux).

## Help and contributing

Found a bug or have an idea? [Open an issue](https://github.com/doatech/ModelGrimoire/issues/new).
Pull requests are welcome, first ones too: [how to contribute](CONTRIBUTING.md). Report security
problems [privately](SECURITY.md). How the app works is in the [docs](docs/README.md).

## Licence

[GPL-3.0-or-later](LICENSE), © 2026 [doatech](https://github.com/doatech). The name "Model Grimoire"
and its logo aren't included: a fork you publish needs a different name ([NOTICE](NOTICE)).
