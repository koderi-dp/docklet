import { useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, CheckCircle2, Loader2, Minus, OctagonX, Power, ShieldAlert, TriangleAlert } from "lucide-react";
import { ConnectionService } from "@bindings/services";
import { OperationStatus, WSLSetupStageState, type Operation, type WSLSetupPlan, type WSLSetupStage } from "@bindings/model";
import { CommandList } from "@/components/connections/wslinstall/CommandList";
import { CopyLogButton, InstallProgress, LogTail } from "@/components/connections/wslinstall/InstallProgress";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { useOperationLogs, useOperations, useOpsStore } from "@/hooks/useOperations";
import { errorMessage } from "@/lib/errors";
import { cn } from "@/lib/utils";
import { WslConfigFix } from "./WslConfigFix";
import { currentStage, DEFAULT_CHOICES, ENGINE_STAGES, engineOptions, linuxUserError, setupNext, stageTone, useSetupOperation, useSetupPlan, type SetupChoices } from "./useWslSetup";

interface Props {
  /** Leave the flow without starting anything. */
  onBack: () => void;
  /** The engine is set up: detect again so it can be chosen. */
  onDone: () => void;
}

/**
 * Sets up a local engine on a Windows that has none: WSL, .wslconfig, a Debian distribution and Docker Engine in it.
 * Shows where each part stands and every command before anything runs. Leaving it never cancels a running setup.
 */
export function WslSetupFlow({ onBack, onDone }: Props) {
  const [choices, setChoices] = useState<SetupChoices>(DEFAULT_CHOICES);
  const [startedId, setStartedId] = useState<string>();
  const op = useSetupOperation(startedId);
  return op ? (
    <RunView op={op} choices={choices} onDone={onDone} onReview={() => setStartedId(undefined)} />
  ) : (
    <PlanView choices={choices} onChange={setChoices} onBack={onBack} onDone={onDone} onStarted={(o) => setStartedId(o.id)} />
  );
}

function PlanView({
  choices,
  onChange,
  onBack,
  onDone,
  onStarted,
}: {
  choices: SetupChoices;
  onChange: (c: SetupChoices) => void;
  onBack: () => void;
  onDone: () => void;
  onStarted: (op: Operation) => void;
}) {
  const [userDraft, setUserDraft] = useState(choices.linuxUser);
  const userError = linuxUserError(userDraft);
  const plan = useSetupPlan(choices);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const p = plan.data;
  const next = setupNext(p);
  const commitUser = () => {
    if (!userError && userDraft !== choices.linuxUser) onChange({ ...choices, linuxUser: userDraft });
  };

  const start = async () => {
    setBusy(true);
    setError(null);
    try {
      const op = await ConnectionService.RunWSLSetup(engineOptions(choices), ENGINE_STAGES);
      useOpsStore.getState().upsert(op);
      onStarted(op);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-sm font-semibold">Set up Docker in WSL</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Docklet installs what is missing below and leaves the rest as it is. Nothing runs until you press the button.
        </p>
      </div>

      {plan.isLoading && <Skeleton className="h-48 w-full" />}
      {plan.error && <ErrorLine text={`This computer could not be inspected: ${errorMessage(plan.error)}`} />}
      {p && (
        <ul className={cn("divide-y rounded-lg border bg-card", plan.isFetching && "opacity-70")}>
          {(p.stages ?? []).map((s) => (
            <StageRow key={s.id} stage={s} onFixed={() => void plan.refetch()} />
          ))}
        </ul>
      )}

      {p && next.kind !== "restart" && next.kind !== "done" && (
        <div className="space-y-3 rounded-lg border bg-muted/30 p-3">
          <div>
            <Label htmlFor="wsl-setup-user" className="text-xs">
              Linux user
            </Label>
            <Input
              id="wsl-setup-user"
              value={userDraft}
              spellCheck={false}
              autoComplete="off"
              aria-invalid={!!userError}
              aria-describedby="wsl-setup-user-help"
              className="mt-1 h-8 max-w-56 font-mono text-sm"
              onChange={(e) => setUserDraft(e.target.value.trim())}
              onBlur={commitUser}
              onKeyDown={(e) => e.key === "Enter" && commitUser()}
            />
            <p id="wsl-setup-user-help" className={cn("mt-1 text-xs", userError ? "text-destructive" : "text-muted-foreground")}>
              {userError ??
                "Created without a password, made the default user and added to the docker and sudo groups. Leave it empty to keep using root."}
            </p>
          </div>
          <div className="flex items-start gap-2">
            <Checkbox id="wsl-setup-config" className="mt-0.5" checked={choices.wslConfig} onCheckedChange={(v) => onChange({ ...choices, wslConfig: v === true })} />
            <Label htmlFor="wsl-setup-config" className="text-xs leading-snug font-normal">
              Create <code className="font-mono">.wslconfig</code> when it does not exist (mirrored networking, no idle shutdown). An existing file is never
              changed by the setup.
            </Label>
          </div>
        </div>
      )}

      {next.kind === "restart" && <RestartNotice />}
      {next.kind === "done" && <SuccessLine text={`Docker Engine is set up in ${p?.distro ?? "the distribution"}. Nothing is left to do.`} />}
      {next.kind === "blocked" && <ErrorLine text={next.reason} />}
      {next.kind === "run" && next.admin && (
        <p className="flex items-start gap-2 text-xs text-muted-foreground">
          <ShieldAlert className="mt-px size-3.5 shrink-0" aria-hidden />
          <span>
            Installing WSL opens a window of its own and Windows asks for administrator rights. Afterwards Windows has to restart; open Docklet again and
            continue here.
          </span>
        </p>
      )}
      {error && <ErrorLine text={error} />}

      <Footer>
        <Button variant="outline" onClick={onBack}>
          Back
        </Button>
        {next.kind === "done" ? (
          <Button onClick={onDone}>Continue</Button>
        ) : (
          <Button onClick={start} disabled={next.kind !== "run" || busy || !!userError || userDraft !== choices.linuxUser || plan.isFetching}>
            {busy && <Loader2 className="animate-spin" />}
            {next.kind === "run" ? next.label : "Set up Docker"}
          </Button>
        )}
      </Footer>
    </div>
  );
}

const STATE_LABEL: Record<string, string> = {
  [WSLSetupStageState.WSLSetupDone]: "Nothing to do",
  [WSLSetupStageState.WSLSetupTodo]: "To do",
  [WSLSetupStageState.WSLSetupBlocked]: "Waiting",
  [WSLSetupStageState.WSLSetupSkipped]: "Skipped",
};

function StageIcon({ stage }: { stage: WSLSetupStage }) {
  const box = "mt-px flex size-5 shrink-0 items-center justify-center rounded-full";
  const tone = stageTone(stage);
  if (tone === "ok") return <span className={cn(box, "bg-success/15 text-success")}><Check className="size-3.5" strokeWidth={3} aria-hidden /></span>;
  if (tone === "warn") return <span className={cn(box, "bg-warning/15 text-warning")}><TriangleAlert className="size-3" aria-hidden /></span>;
  if (stage.state === WSLSetupStageState.WSLSetupTodo) return <span className={cn(box, "border border-primary/50")}><span className="size-1.5 rounded-full bg-primary" /></span>;
  return <span className={cn(box, "bg-muted text-muted-foreground")}><Minus className="size-3.5" aria-hidden /></span>;
}

function StageRow({ stage, onFixed }: { stage: WSLSetupStage; onFixed: () => void }) {
  const steps = stage.steps ?? [];
  const warnings = stage.warnings ?? [];
  const todo = stage.state === WSLSetupStageState.WSLSetupTodo;
  return (
    <li className="flex gap-3 px-4 py-3">
      <StageIcon stage={stage} />
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline justify-between gap-3">
          <p className="text-sm font-medium">{stage.title}</p>
          <span className={cn("shrink-0 text-xs", todo ? "font-medium text-foreground" : "text-muted-foreground")}>{STATE_LABEL[stage.state] ?? stage.state}</span>
        </div>
        <p className="mt-0.5 text-xs break-words text-muted-foreground">{stage.detail}</p>
        {todo && (stage.needsAdmin || stage.needsReboot) && (
          <p className="mt-1 text-xs text-warning">
            {[stage.needsAdmin && "Needs administrator rights", stage.needsReboot && "Windows must restart afterwards"].filter(Boolean).join(" · ")}
          </p>
        )}
        {warnings.length > 0 && (
          <ul className="mt-1.5 space-y-1 border-l pl-3">
            {warnings.map((w) => (
              <li key={w} className="text-xs break-words text-warning">
                {w}
              </li>
            ))}
          </ul>
        )}
        {stage.id === "wslconfig" && warnings.length > 0 && <WslConfigFix onApplied={onFixed} />}
        {todo && steps.length > 0 && <CommandList steps={steps} />}
      </div>
    </li>
  );
}

function RunView({ op, choices, onDone, onReview }: { op: Operation; choices: SetupChoices; onDone: () => void; onReview: () => void }) {
  const { lines } = useOperationLogs(op.id, true);
  const { cancel } = useOperations();
  const qc = useQueryClient();
  const running = op.status === OperationStatus.OpRunning;
  const succeeded = op.status === OperationStatus.OpSucceeded;
  // After the run the plan says what is true now: finished, or waiting for the restart.
  const plan = useSetupPlan(choices, !running);
  useEffect(() => {
    if (!running) void qc.invalidateQueries({ queryKey: ["wsl-setup-plan"] });
  }, [running, qc]);
  const after: WSLSetupPlan | undefined = running ? undefined : plan.data;
  const next = setupNext(after);
  const stage = currentStage(lines);

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-sm font-semibold">{running ? "Setting up Docker in WSL" : succeeded ? "Setup finished" : op.status === OperationStatus.OpCancelled ? "Setup cancelled" : "Setup failed"}</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {running ? `${stage ?? "Starting"}. Leaving this screen does not stop the setup.` : "Copy the log if you need to report a problem."}
        </p>
      </div>
      {running && <InstallProgress op={op} lines={lines} />}
      {succeeded && next.kind === "loading" && <Skeleton className="h-11 w-full" />}
      {succeeded && next.kind === "restart" && <RestartNotice />}
      {succeeded && next.kind === "done" && <SuccessLine text={`Docker Engine is set up in ${after?.distro ?? "the distribution"}.`} />}
      {succeeded && (next.kind === "run" || next.kind === "blocked") && (
        <ErrorLine text={next.kind === "blocked" ? next.reason : "The setup ran, but something is still left to do. Review the stages and run it again."} />
      )}
      {!running && !succeeded && (
        <div className="space-y-2">
          <ErrorLine
            text={op.status === OperationStatus.OpCancelled ? "The setup was cancelled. What had already finished was not undone." : op.error || "The setup failed."}
          />
          <LogTail lines={lines.slice(-30)} />
        </div>
      )}
      <Footer className="sm:justify-between">
        <div className="flex gap-2">
          {running ? (
            <Button variant="outline" onClick={() => void cancel(op.id)}>
              <OctagonX />
              Cancel setup
            </Button>
          ) : (
            <CopyLogButton lines={lines} />
          )}
        </div>
        <div className="flex gap-2">
          {!running && !(succeeded && next.kind === "done") && (
            <Button variant="outline" onClick={onReview}>
              {succeeded ? "Review" : "Retry"}
            </Button>
          )}
          {succeeded && next.kind === "done" && <Button onClick={onDone}>Continue</Button>}
        </div>
      </Footer>
    </div>
  );
}

function RestartNotice() {
  return (
    <div role="status" className="flex gap-3 rounded-md border border-warning/40 bg-warning/10 p-3 text-sm">
      <Power className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden />
      <div>
        <p className="font-medium">Restart Windows to finish installing WSL</p>
        <p className="mt-0.5 text-muted-foreground">After the restart, open Docklet and choose Set up Docker in WSL again. It continues with the distribution and Docker Engine.</p>
      </div>
    </div>
  );
}

function SuccessLine({ text }: { text: string }) {
  return (
    <p role="status" className="flex items-center gap-2 rounded-md border border-success/30 bg-success/10 p-3 text-sm text-success">
      <CheckCircle2 className="size-4 shrink-0" />
      {text}
    </p>
  );
}

function ErrorLine({ text }: { text: string }) {
  return (
    <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/10 p-3 text-sm break-words text-destructive">
      {text}
    </p>
  );
}

function Footer({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("flex flex-wrap items-center justify-end gap-2", className)}>{children}</div>;
}
