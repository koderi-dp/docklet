import { useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Copy, ExternalLink } from "lucide-react";
import { WslSetupFlow } from "@/components/connections/wslsetup/WslSetupFlow";
import { SETUP_KIND, useSetupOperation } from "@/components/connections/wslsetup/useWslSetup";
import { Button } from "@/components/ui/button";
import { copyToClipboard } from "@/lib/clipboard";
import { toastError } from "@/lib/errors";
import { Panel } from "./StepFrame";

const WSL_DOCS = "https://learn.microsoft.com/windows/wsl/install";
const DOCKER_DOCS = "https://docs.docker.com/engine/install/";
const DOCKER_DESKTOP_MAC = "https://docs.docker.com/desktop/setup/install/mac-install/";

function openUrl(url: string) {
  Browser.OpenURL(url).catch((e) => toastError("Could not open the browser", e));
}

/** Windows without a distribution: Docklet can set one up, or the user does it by hand. */
function WindowsNothingFound({ onRecheck }: { onRecheck: () => void }) {
  const running = !!useSetupOperation(SETUP_KIND);
  const [open, setOpen] = useState(false);
  if (open || running) {
    return (
      <Panel className="p-5">
        <WslSetupFlow onBack={() => setOpen(false)} onDone={onRecheck} />
      </Panel>
    );
  }
  return (
    <Panel className="p-5">
      <h2 className="text-sm font-semibold">A local engine needs WSL</h2>
      <p className="mt-1 text-sm text-muted-foreground">
        Docker Engine runs inside a WSL distribution on Windows, and none was found on this computer. Docklet can set it up: WSL, a Debian distribution and
        Docker Engine in it. You see every step before anything runs.
      </p>
      <Button className="mt-3" onClick={() => setOpen(true)}>
        Set up Docker in WSL…
      </Button>
      <p className="mt-4 text-xs text-muted-foreground">Or do it yourself: open a terminal as administrator, run this, restart, and check again.</p>
      <div className="mt-1.5 flex items-center justify-between gap-2 rounded-md border bg-muted/40 py-1.5 pr-1.5 pl-3">
        <code className="font-mono text-sm">wsl --install</code>
        <Button variant="outline" size="sm" onClick={() => copyToClipboard("wsl --install", "Command")}>
          <Copy />
          Copy
        </Button>
      </div>
      <Button variant="link" size="sm" className="mt-1 -ml-2.5" onClick={() => openUrl(WSL_DOCS)}>
        <ExternalLink />
        Microsoft guide to installing WSL
      </Button>
    </Panel>
  );
}

/** No engine and no distribution to put one in. On Windows Docklet offers to set one up; elsewhere it points to the install guide. */
export function NothingFound({ os, onRecheck }: { os: string; onRecheck: () => void }) {
  if (os === "windows") return <WindowsNothingFound onRecheck={onRecheck} />;
  const mac = os === "darwin";
  return (
    <Panel className="p-5">
      <h2 className="text-sm font-semibold">No Docker Engine found</h2>
      <p className="mt-1 text-sm text-muted-foreground">
        No Docker socket was found on this computer. Install Docker {mac ? "Desktop (or Colima or OrbStack)" : "Engine"} and start it, then check again.
      </p>
      <Button variant="link" size="sm" className="mt-1 -ml-2.5" onClick={() => openUrl(mac ? DOCKER_DESKTOP_MAC : DOCKER_DOCS)}>
        <ExternalLink />
        Docker install guide
      </Button>
    </Panel>
  );
}
