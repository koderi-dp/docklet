import { useQuery } from "@tanstack/react-query";
import { ConnectionService } from "@bindings/services";
import { OperationStatus, WSLSetupStageState, type Operation, type WSLSetupOptions, type WSLSetupPlan, type WSLSetupStage } from "@bindings/model";
import { useOpsStore } from "@/hooks/useOperations";
import type { RowTone } from "@/lib/onboardingDetect";

export const SETUP_KIND = "wsl.setup";

/** The stages that lead to a running engine. The Windows tools (CLI, proxy, DOCKER_HOST) are a separate, optional part. */
export const ENGINE_STAGES = ["wsl", "wslconfig", "distro", "engine"];

export interface SetupChoices {
  /** Linux user to create and make the default; empty keeps root. */
  linuxUser: string;
  /** Create .wslconfig when the file does not exist. */
  wslConfig: boolean;
}

export const DEFAULT_CHOICES: SetupChoices = { linuxUser: "debian", wslConfig: true };

const LINUX_USER = /^[a-z_][a-z0-9_-]{0,31}$/;

/** Why the Linux user name cannot be used, or null. Empty is allowed: the distribution then keeps root. */
export function linuxUserError(name: string): string | null {
  if (name === "") return null;
  if (name === "root") return "root already exists. Leave the field empty to keep using root.";
  if (!LINUX_USER.test(name)) return "Use lower-case letters, digits, - and _, starting with a letter.";
  return null;
}

/**
 * The options of the engine path. No TCP listener, no proxy, no login entries and no smoke tests:
 * Docklet talks to the engine through wsl.exe and needs none of them.
 */
export function engineOptions(c: SetupChoices): WSLSetupOptions {
  return {
    distro: "Debian",
    linuxUser: c.linuxUser,
    port: 0,
    noAutostart: true,
    noWslConfig: !c.wslConfig,
    noProxy: true,
    skipSmokeTest: true,
    test: false,
    upgrade: false,
    force: false,
  };
}

export const setupPlanKey = (c: SetupChoices) => ["wsl-setup-plan", c.linuxUser, c.wslConfig] as const;

/** Read-only inspection of this computer: where each stage stands and what it would run. */
export function useSetupPlan(c: SetupChoices, enabled = true) {
  return useQuery({
    queryKey: setupPlanKey(c),
    queryFn: () => ConnectionService.WSLSetupPlan(engineOptions(c), ENGINE_STAGES),
    enabled: enabled && linuxUserError(c.linuxUser) === null,
    retry: false,
    staleTime: 0,
  });
}

/** The setup operation with this id, or else the one that is running now. */
export function useSetupOperation(id?: string): Operation | undefined {
  return useOpsStore((s) => {
    if (id) return s.ops[id];
    return Object.values(s.ops)
      .filter((o) => o.kind === SETUP_KIND && o.status === OperationStatus.OpRunning)
      .sort((a, b) => b.startedAt - a.startedAt)[0];
  });
}

const STAGE_LINE = /^==> (.+)$/;

/** The stage the backend last announced in the log. */
export function currentStage(lines: string[]): string | null {
  for (let i = lines.length - 1; i >= 0; i--) {
    const m = STAGE_LINE.exec(lines[i]);
    if (m) return m[1];
  }
  return null;
}

export function stageTone(s: WSLSetupStage): RowTone {
  if (s.state === WSLSetupStageState.WSLSetupDone) return (s.warnings ?? []).length > 0 ? "warn" : "ok";
  if (s.state === WSLSetupStageState.WSLSetupBlocked) return "warn";
  return "none";
}

export type SetupNext =
  | { kind: "loading" }
  | { kind: "restart" } // WSL was installed; nothing more until Windows has restarted
  | { kind: "done" } // nothing left to do
  | { kind: "blocked"; reason: string } // a stage cannot run and nothing before it can either
  | { kind: "run"; label: string; admin: boolean };

/** What the one primary button does for this plan. */
export function setupNext(plan: WSLSetupPlan | undefined): SetupNext {
  if (!plan) return { kind: "loading" };
  if (plan.rebootPending) return { kind: "restart" };
  const stages = plan.stages ?? [];
  const todo = stages.filter((s) => s.state === WSLSetupStageState.WSLSetupTodo);
  if (todo.length === 0) {
    const blocked = stages.find((s) => s.state === WSLSetupStageState.WSLSetupBlocked);
    return blocked ? { kind: "blocked", reason: blocked.detail } : { kind: "done" };
  }
  const first = todo[0];
  if (first.needsReboot) return { kind: "run", label: "Install WSL", admin: first.needsAdmin };
  return { kind: "run", label: "Set up Docker", admin: todo.some((s) => s.needsAdmin) };
}
