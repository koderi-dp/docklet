import { useEffect, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, CheckCircle2, Minus, OctagonX, Power, TriangleAlert } from "lucide-react";
import { OperationStatus, WSLSetupStageState, type Operation, type WSLSetupOptions, type WSLSetupPlan, type WSLSetupStage } from "@bindings/model";
import { CommandList } from "@/components/connections/wslinstall/CommandList";
import { CopyLogButton, InstallProgress, LogTail } from "@/components/connections/wslinstall/InstallProgress";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useOperationLogs, useOperations } from "@/hooks/useOperations";
import { cn } from "@/lib/utils";
import { WslConfigFix } from "./WslConfigFix";
import { currentStage, setupNext, stageTone, useSetupPlan } from "./useWslSetup";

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

/** The stages of a plan, each with what was found and, when it has work, its commands. */
export function StageList({ plan, fetching, onChanged }: { plan: WSLSetupPlan; fetching?: boolean; onChanged: () => void }) {
  return (
    <ul className={cn("divide-y rounded-lg border bg-card", fetching && "opacity-70")}>
      {(plan.stages ?? []).map((s) => (
        <StageRow key={s.id} stage={s} onFixed={onChanged} />
      ))}
    </ul>
  );
}

const withoutVerify = (stages: string[]) => stages.filter((s) => s !== "verify");

interface RunProps {
  op: Operation;
  /** What was asked for: after the run the same question says what is true now. */
  options: WSLSetupOptions;
  stages: string[];
  /** Heading while it runs, for example "Setting up Docker in WSL". */
  runningTitle: string;
  /** Shown when nothing is left to do. */
  doneText: (plan: WSLSetupPlan) => ReactNode;
  doneLabel: string;
  onDone: () => void;
  /** Back to the stages, to look or to run again. */
  onReview: () => void;
  /** Extra advice under a failure. */
  failHint?: ReactNode;
}

/** A running or finished setup: progress and log, then what is true now. */
export function SetupRun({ op, options, stages, runningTitle, doneText, doneLabel, onDone, onReview, failHint }: RunProps) {
  const { lines } = useOperationLogs(op.id, true);
  const { cancel } = useOperations();
  const qc = useQueryClient();
  const running = op.status === OperationStatus.OpRunning;
  const succeeded = op.status === OperationStatus.OpSucceeded;
  // After the run the plan says what is true now: finished, or waiting for the restart.
  // Without the verification: it has just run, and with the tests asked for it would always read "to do".
  const plan = useSetupPlan(options, withoutVerify(stages), !running);
  useEffect(() => {
    if (!running) void qc.invalidateQueries({ queryKey: ["wsl-setup-plan"] });
  }, [running, qc]);
  const after: WSLSetupPlan | undefined = running ? undefined : plan.data;
  const next = setupNext(after);
  const stage = currentStage(lines);

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-sm font-semibold">{running ? runningTitle : succeeded ? "Setup finished" : op.status === OperationStatus.OpCancelled ? "Setup cancelled" : "Setup failed"}</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {running ? `${stage ?? "Starting"}. Leaving this screen does not stop the setup.` : "Copy the log if you need to report a problem."}
        </p>
      </div>
      {running && <InstallProgress op={op} lines={lines} />}
      {succeeded && next.kind === "loading" && <Skeleton className="h-11 w-full" />}
      {succeeded && next.kind === "restart" && <RestartNotice />}
      {succeeded && next.kind === "done" && after && <SuccessLine>{doneText(after)}</SuccessLine>}
      {succeeded && (next.kind === "run" || next.kind === "blocked") && (
        <ErrorLine text={next.kind === "blocked" ? next.reason : "The setup ran, but something is still left to do. Review the stages and run it again."} />
      )}
      {!running && !succeeded && (
        <div className="space-y-2">
          <ErrorLine
            text={op.status === OperationStatus.OpCancelled ? "The setup was cancelled. What had already finished was not undone." : op.error || "The setup failed."}
          />
          <LogTail lines={lines.slice(-30)} />
          {failHint && op.status !== OperationStatus.OpCancelled && <p className="text-xs text-muted-foreground">{failHint}</p>}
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
          {succeeded && next.kind === "done" && <Button onClick={onDone}>{doneLabel}</Button>}
        </div>
      </Footer>
    </div>
  );
}

export function RestartNotice() {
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

export function SuccessLine({ children }: { children: ReactNode }) {
  return (
    <p role="status" className="flex items-center gap-2 rounded-md border border-success/30 bg-success/10 p-3 text-sm text-success">
      <CheckCircle2 className="size-4 shrink-0" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

export function ErrorLine({ text }: { text: string }) {
  return (
    <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/10 p-3 text-sm break-words text-destructive">
      {text}
    </p>
  );
}

export function Footer({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("flex flex-wrap items-center justify-end gap-2", className)}>{children}</div>;
}
