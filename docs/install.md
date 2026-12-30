# Installing and running

## Windows

Download `ModelGrimoire-portable.zip` from
[Releases](https://github.com/doatech/ModelGrimoire/releases), unzip it into a folder of its own and
run `ModelGrimoire.exe`. There is no installer: its settings, database and logs stay in that
folder.

The first time, Windows may say "Windows protected your PC", because the app isn't signed with a
paid certificate. Choose **More info**, then **Run anyway**. You see it once for each release you
download by hand. Updates installed from Settings › About don't show it, and are checked against
the project's own signature first.

## Linux

The Linux build has no window of its own: it runs a server, and you use it in a browser.

1. Download `ModelGrimoire-linux-amd64.tar.gz` from
   [Releases](https://github.com/doatech/ModelGrimoire/releases) and unpack it.
2. Start it with your models folder:

   ```bash
   ModelGrimoire/modelgrimoire -library ~/ComfyUI/models
   ```

3. Open the address it prints.

The address ends in a token, which is what lets a page use the app. It is printed only in a
terminal: started with its output in a file (`nohup`, `> log`) or as a service, the app prints
the address without it. To see the whole address then, run `modelgrimoire` again in a terminal,
with the same `-data` if you gave one: it prints the running app's address and quits.

It doesn't update itself: unpack a new release over the old one.

### On a GPU server

It answers only on the machine it runs on, so reach it through an SSH tunnel from your own PC, then
open the address it printed:

```bash
ssh -L 7788:127.0.0.1:7788 server
```

The port must be the same at both ends. If Model Grimoire also runs on your PC, start the server's
with `-port 7789` and use 7789 in the tunnel.

Write `127.0.0.1`, as the app prints it, in the tunnel and in the browser, not `localhost`, and
use the port it printed: the app takes another when 7788 is taken. On a server other people use,
that address is the one sure to be the app's.

It stops when the terminal that started it closes, and downloads carry on from where they were at
the next start. To keep it running after you log out, start it with `nohup` or in `tmux`.

## Options

`-help` lists them all, on either system.
