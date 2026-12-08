import { useState } from "react";
import { Loader2, Terminal } from "lucide-react";
import { ConnectionService } from "@bindings/services";
import type { Operation } from "@bindings/model";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { useOpsStore } from "@/hooks/useOperations";
import { errorMessage } from "@/lib/errors";
import { isWindows } from "@/lib/platform";
import { cn } from "@/lib/utils";
import { ErrorLine, Footer, SetupRun, StageList, SuccessLine } from "./SetupParts";
import { DEFAULT_TOOLS, setupNext, TCP_PORT, TOOLS_KIND, toolsOptions, toolsStages, useSetupOperation, useSetupPlan, type ToolsChoices } from "./useWslSetup";

/**
 * The offer to make `docker` work in Windows terminals for an engine that runs in a WSL distribution.
 * Docklet itself does not need it. Shown on Windows only.
 */
export function WindowsToolsCard({ distro, className }: { distro: string; className?: string }) {
  const [open, setOpen] = useState(false);
  const running = useSetupOperation(TOOLS_KIND);
  if (!isWindows || !distro) return null;
  return (
    <>
      <div className={cn("flex flex-wrap items-center gap-3 rounded-lg border bg-muted/30 p-3 text-sm", className)}>
        <Terminal className="size-4 shrink-0 text-muted-foreground" aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="font-medium">{running ? "Setting up Docker for Windows terminals…" : "Use Docker from Windows terminals"}</p>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {running
              ? "Running in the background. It is also listed in Operations."
              : `Optional. Makes docker, docker compose and docker buildx in PowerShell and other Windows programs talk to the engine in ${distro}. Docklet does not need it.`}
          </p>
        </div>
        <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
          {running ? "Show progress" : "Set up…"}
        </Button>
      </div>
      {open && (
        <Dialog open onOpenChange={(o) => !o && setOpen(false)}>
          <DialogContent className="max-h-[90vh] gap-4 overflow-y-auto sm:max-w-[600px]">
            <DialogHeader>
              <DialogTitle>Use Docker from Windows terminals</DialogTitle>
              <DialogDescription>Closing this window does not stop a setup that is running.</DialogDescription>
            </DialogHeader>
            <WindowsToolsFlow distro={distro} onClose={() => setOpen(false)} />
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

function WindowsToolsFlow({ distro, onClose }: { distro: string; onClose: () => void }) {
  const [choices, setChoices] = useState<ToolsChoices>(DEFAULT_TOOLS);
  const [startedId, setStartedId] = useState<string>();
  const op = useSetupOperation(TOOLS_KIND, startedId);
  if (op) {
    return (
      <SetupRun
        op={op}
        options={toolsOptions(distro, choices)}
        stages={toolsStages(choices)}
        runningTitle="Setting up Docker for Windows terminals"
        doneText={(p) => <DoneText host={p.dockerHost} changed />}
        doneLabel="Done"
        onDone={onClose}
        onReview={() => setStartedId(undefined)}
        failHint={
          choices.tcp
            ? undefined
            : `If docker-wsl-proxy did not come up, go back, tick the TCP listener and run it again: docker then uses tcp://127.0.0.1:${TCP_PORT} instead of the pipe.`
        }
      />
    );
  }
  return <ToolsPlan distro={distro} choices={choices} onChange={setChoices} onClose={onClose} onStarted={(o) => setStartedId(o.id)} />;
}

function DoneText({ host, changed }: { host?: string; changed?: boolean }) {
  return (
    <>
      Docker works from Windows terminals.{" "}
      {host ? (
        <>
          DOCKER_HOST is <code className="font-mono text-xs">{host}</code>.{changed && " Open a new terminal to pick it up."}
        </>
      ) : (
        "DOCKER_HOST was left as it is."
      )}
    </>
  );
}

function ToolsPlan({
  distro,
  choices,
  onChange,
  onClose,
  onStarted,
}: {
  distro: string;
  choices: ToolsChoices;
  onChange: (c: ToolsChoices) => void;
  onClose: () => void;
  onStarted: (op: Operation) => void;
}) {
  const options = toolsOptions(distro, choices);
  const stages = toolsStages(choices);
  const plan = useSetupPlan(options, stages);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const p = plan.data;
  const next = setupNext(p);

  const start = async () => {
    setBusy(true);
    setError(null);
    try {
      const op = await ConnectionService.RunWSLSetup(options, stages);
      useOpsStore.getState().upsert(op);
      onStarted(op);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  const option = (id: keyof ToolsChoices, label: string, hint: string) => (
    <div className="flex items-start gap-2">
      <Checkbox id={`wsl-tools-${id}`} className="mt-0.5" checked={choices[id]} onCheckedChange={(v) => onChange({ ...choices, [id]: v === true })} />
      <div>
        <Label htmlFor={`wsl-tools-${id}`} className="text-xs leading-snug">
          {label}
        </Label>
        <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>
      </div>
    </div>
  );

  return (
    <div className="space-y-4">
      <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
        <li>
          Installs the Docker CLI, Buildx and Compose for Windows with <code className="font-mono text-xs">winget</code>.
        </li>
        <li>
          Installs <code className="font-mono text-xs">docker-wsl-proxy</code> (a pinned release, checksum verified). It serves the pipe Windows tools expect and
          translates <code className="font-mono text-xs">C:\…</code> paths, so bind mounts of Windows folders work.
        </li>
        <li>
          Sets your user variable <code className="font-mono text-xs">DOCKER_HOST</code>. Nothing is changed for other users or system-wide.
        </li>
      </ul>

      <div className="space-y-3 rounded-lg border bg-muted/30 p-3">
        {option("autostart", "Start at Windows login", `Adds login entries that start ${distro} (and with it Docker) and the proxy, each without a window.`)}
        {option(
          "tcp",
          `Also listen on 127.0.0.1:${TCP_PORT}`,
          "For tools that cannot use the pipe, and as the fallback when the proxy fails. No authentication: every program on this computer can control Docker through it. Docker is restarted, which stops running containers.",
        )}
        {option("test", "Run a test afterwards", "Runs a container, a build and a Compose project, and removes them again. Pulls a few small images.")}
      </div>

      {plan.isLoading && <Skeleton className="h-48 w-full" />}
      {plan.error && <ErrorLine text={`This computer could not be inspected: ${errorMessage(plan.error)}`} />}
      {p && <StageList plan={p} fetching={plan.isFetching} onChanged={() => void plan.refetch()} />}

      {next.kind === "done" && (
        <SuccessLine>
          <DoneText host={p?.dockerHost} />
        </SuccessLine>
      )}
      {next.kind === "blocked" && <ErrorLine text={next.reason} />}
      {next.kind === "restart" && <ErrorLine text="WSL was installed; restart Windows first." />}
      {error && <ErrorLine text={error} />}

      <Footer>
        <Button variant="outline" onClick={onClose}>
          {next.kind === "done" ? "Close" : "Cancel"}
        </Button>
        {next.kind !== "done" && (
          <Button onClick={start} disabled={next.kind !== "run" || busy || plan.isFetching}>
            {busy && <Loader2 className="animate-spin" />}
            Set up
          </Button>
        )}
      </Footer>
    </div>
  );
}
