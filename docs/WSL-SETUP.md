# Docker in WSL without Docker Desktop

On Windows, Docklet can set up a local Docker Engine inside a WSL 2 distribution and, if you want, make `docker` work in Windows terminals too. The same code runs in the app and in the command-line program `docklet-setup.exe`.

Every part looks at the computer first and does only what is missing. Running it again on a computer that is set up changes nothing.

## In the app

**No engine yet.** When first-run setup finds no engine and no WSL distribution, choose **Set up Docker in WSL…**. It shows four stages, with what was found and every command it would run:

| Stage | What it does |
|---|---|
| WSL | Runs `wsl --install --no-distribution`. Windows asks for administrator rights, and has to restart afterwards. Open Docklet again and continue. |
| .wslconfig | Creates `%USERPROFILE%\.wslconfig` with mirrored networking and no idle shutdown, only when the file does not exist. |
| Debian distribution | Runs `wsl --install -d Debian --no-launch`. |
| Docker Engine | Installs Docker Engine from Docker's apt repository, enables systemd, and creates the Linux user you named (no password; member of `docker` and `sudo`). |

If `.wslconfig` already exists it is not changed by the setup. When it lacks the two settings, the stage says so and offers **Show the change Docklet can make…**: you see the exact lines and the whole file afterwards, and only then can you apply it. The original is kept as `.wslconfig.bak-before-docklet`. WSL reads the file when it starts, so the change applies after the next `wsl --shutdown`; Docklet does not run that for you.

**Docker from Windows terminals (optional).** Docklet talks to the engine through `wsl.exe` and needs nothing else. To use `docker`, `docker compose` and `docker buildx` in PowerShell or other Windows programs, use **Use Docker from Windows terminals** (at the end of first-run setup, and on the Connections page under a connected WSL connection). It:

- installs the Docker CLI, Buildx and Compose with `winget`, and registers the plugin folder in `%USERPROFILE%\.docker\config.json` (a copy is kept as `config.json.bak-before-setup`);
- installs [docker-wsl-proxy](https://github.com/koderi-dp/docker-wsl-proxy) to `%LOCALAPPDATA%\Programs\docker-wsl-proxy` from a pinned release, after checking its SHA-256. It serves `\\.\pipe\docker_engine` and translates `C:\…` paths, so bind mounts of Windows folders work;
- sets your user variable `DOCKER_HOST` to `npipe:////./pipe/docker_engine`;
- with **Start at Windows login**, adds the login entries `WslDockerEngine` and `DockerWslProxy` (under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`).

**Also listen on 127.0.0.1:2375** is off by default. It makes `dockerd` listen on a loopback TCP port, for tools that cannot use the pipe, and is what `DOCKER_HOST` falls back to when the proxy does not work. The port has no authentication: every program on the computer can control Docker through it. Turning it on restarts Docker.

If another program already serves the pipe (Docker Desktop, for example), the proxy is not installed.

## From the command line

`docklet-setup.exe` is attached to each release (it is not part of the installer). It does everything above in one run and defaults to the choices of the script it replaces: Debian, a Linux user `debian`, the TCP listener on port 2375, the proxy, login entries, and tests at the end when something changed.

```
docklet-setup.exe -Check     # report what would be done; changes nothing
docklet-setup.exe            # do it
```

| Flag | Meaning |
|---|---|
| `-Check` | Only report. Exit code 0: nothing to do; 10: something to do. |
| `-Distro <name>` | Distribution to use (default `Debian`; Debian and Ubuntu are supported). |
| `-LinuxUser <name>` | Linux user to create (default `debian`). |
| `-Port <n>` | Loopback TCP port of dockerd (default 2375). |
| `-NoProxy` | Do not install docker-wsl-proxy; `DOCKER_HOST` then points at the TCP port. |
| `-NoAutostart` | No login entry for the distribution. |
| `-NoWslConfig` | Do not create `.wslconfig`. |
| `-SkipSmokeTest` / `-Test` | Never run the tests / run them even when nothing changed. |
| `-Upgrade` | Also upgrade what is installed (restarts containers when the engine is newer). |
| `-Force` | Continue although another Docker engine seems to be running. |

Exit codes: 0 done, 1 a step or check failed, 2 wrong arguments, 10 something left to do, 3010 Windows must restart (run it again afterwards).

Unlike the app, `docklet-setup.exe` never changes an existing `.wslconfig`; it only warns.

## Good to know

- All WSL 2 distributions share one virtual machine and one network. Two Docker engines in two distributions get in each other's way, so the setup stops when it sees another engine's `docker0` in a distribution that has no engine of its own (`-Force` overrides).
- The Linux user has no password. To use `sudo`, set one: `wsl -d Debian -u root passwd debian`.
- Without the proxy, bind mounts of Windows folders have to be written as `/mnt/c/...`.
- Nothing is rolled back when a step fails. Fix the cause and run it again; finished steps are skipped.

## Undoing it

- Windows side: delete the two login entries, remove the `DOCKER_HOST` user variable, delete `%LOCALAPPDATA%\Programs\docker-wsl-proxy`, and uninstall `Docker.DockerCLI`, `Docker.Buildx` and `Docker.DockerCompose` with `winget uninstall`.
- Engine: `wsl --unregister Debian` removes the distribution with everything in it, including images, containers and volumes.
- `.wslconfig` and `config.json`: restore the backup next to the file, or delete the lines.
