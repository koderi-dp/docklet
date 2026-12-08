import { useState } from "react";
import { Loader2, ShieldAlert } from "lucide-react";
import { ConnectionService } from "@bindings/services";
import type { Operation } from "@bindings/model";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { useOpsStore } from "@/hooks/useOperations";
import { errorMessage } from "@/lib/errors";
import { cn } from "@/lib/utils";
import { ErrorLine, Footer, RestartNotice, SetupRun, StageList, SuccessLine } from "./SetupParts";
import { DEFAULT_CHOICES, ENGINE_STAGES, engineOptions, linuxUserError, SETUP_KIND, setupNext, useSetupOperation, useSetupPlan, type SetupChoices } from "./useWslSetup";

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
  const op = useSetupOperation(SETUP_KIND, startedId);
  return op ? (
    <SetupRun
      op={op}
      options={engineOptions(choices)}
      stages={ENGINE_STAGES}
      runningTitle="Setting up Docker in WSL"
      doneText={(p) => `Docker Engine is set up in ${p.distro}.`}
      doneLabel="Continue"
      onDone={onDone}
      onReview={() => setStartedId(undefined)}
    />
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
  const plan = useSetupPlan(engineOptions(choices), ENGINE_STAGES, linuxUserError(choices.linuxUser) === null);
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
      {p && <StageList plan={p} fetching={plan.isFetching} onChanged={() => void plan.refetch()} />}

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
      {next.kind === "done" && <SuccessLine>Docker Engine is set up in {p?.distro ?? "the distribution"}. Nothing is left to do.</SuccessLine>}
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
