Model Grimoire {{version}}, for Windows 10 and 11: one portable exe with nothing to install.

## Download

Unzip `ModelGrimoire-portable.zip` into a folder of your own and run `ModelGrimoire.exe`. Its settings, library database and logs go beside it.

- `ModelGrimoire-portable.zip`: SHA256 `{{sha256}}`
- `SHA256SUMS` and `SHA256SUMS.sig`: the zip's and the Linux archive's hashes, signed with Model Grimoire's Ed25519 key. An update the app installs itself is checked against that signature first.

Already running Model Grimoire? Settings › About installs this version and restarts.

## Linux

`ModelGrimoire-linux-amd64.tar.gz` runs the app on Linux without a window, for a GPU server or a desktop: unpack it and run `ModelGrimoire/modelgrimoire`. In a terminal it prints its address with its key (to a file or a service's log it prints the address without the key: run it again in a terminal to see it whole); open that in a browser on the same machine, or on yours through an SSH tunnel that keeps the port (`ssh -L 7788:127.0.0.1:7788 server`; if Model Grimoire runs on your PC too, start the server with `-port 7789` and tunnel 7789). `-library <folder>` adds your models folder, as there is no folder dialog. Its hash is in `SHA256SUMS`; it doesn't update itself, so a new release is unpacked over it by hand.

## Windows SmartScreen

The exe isn't signed with a paid code-signing certificate, so on the first download of a release Windows may say "Windows protected your PC". To run it anyway, choose **More info**, then **Run anyway**. You'll see this once per release you download by hand; updates the app installs itself don't meet it, and are checked against its own signature instead.

## What changed in v1.0.2

- **Flux.3 is a base model of its own.** It was read as Flux.1, so with base model subfolders its LoRAs were saved in `loras/Flux`; they now go in `loras/Flux3`.
- **MiniMax H3 and MOSS-Image are recognised from their files.** ComfyUI's MiniMax H3 files, which had no type before, are now diffusion models.
- **Tidy up stops listing duplicates it has already linked.** In a library copied to another drive or put back from a backup, they stayed in the list as space to free. No files were harmed, and a rescan clears a list that has them.

Models already in your library as Flux.1 keep that label, and files already saved stay where they are.

There is no v1.0.1: it was withdrawn moments after it was published, over a fault in the release's own update check and not in the app.

Every commit since v1.0.0: https://github.com/doatech/ModelGrimoire/compare/v1.0.0...{{version}}

The source, the issues and how to report a problem: https://github.com/doatech/ModelGrimoire

## Performance

The speed and memory budgets, the numbers last measured against them and their date are in docs/performance.md, with what isn't measured yet. They come from GitHub's Windows and Linux runners, not from the reference PC: https://github.com/doatech/ModelGrimoire/blob/{{version}}/docs/performance.md#budgets
