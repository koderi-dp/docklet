import { useQuery } from "@tanstack/react-query";
import { ConnectionService } from "@bindings/services";
import { OperationStatus, WSLSetupStageState, type Operation, type WSLSetupOptions, type WSLSetupPlan, type WSLSetupStage } from "@bindings/model";
import { useOpsStore } from "@/hooks/useOperations";
import type { RowTone } from "@/lib/onboardingDetect";

export const SETUP_KIND = "wsl.setup";
/** A run without the distribution stage: only the Windows side (and, for the TCP listener, the engine's settings). */
export const TOOLS_KIND = "wsl.setup-windows";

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

/** Read-only inspection of this computer: where each of the stages stands and what it would run. */
export function useSetupPlan(options: WSLSetupOptions, stages: string[], enabled = true) {
  return useQuery({
    queryKey: ["wsl-setup-plan", JSON.stringify(options), stages.join(",")],
    queryFn: () => ConnectionService.WSLSetupPlan(options, stages),
    enabled,
    retry: false,
    staleTime: 0,
  });
}

/** The operation with this id, or else the one of this kind that is running now. */
export function useSetupOperation(kind: string, id?: string): Operation | undefined {
  return useOpsStore((s) => {
    if (id) return s.ops[id];
    return Object.values(s.ops)
      .filter((o) => o.kind === kind && o.status === OperationStatus.OpRunning)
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

export interface ToolsChoices {
  /** Start the distribution (and the proxy) at Windows login. */
  autostart: boolean;
  /** Also let dockerd listen on 127.0.0.1:2375, without authentication. */
  tcp: boolean;
  /** Run a container, a build and a Compose project afterwards. */
  test: boolean;
}

export const DEFAULT_TOOLS: ToolsChoices = { autostart: true, tcp: false, test: false };
export const TCP_PORT = 2375;

/** The options of the Windows side for an engine that already runs in this distribution. Users and .wslconfig are left alone. */
export function toolsOptions(distro: string, c: ToolsChoices): WSLSetupOptions {
  return {
    distro,
    linuxUser: "",
    port: c.tcp ? TCP_PORT : 0,
    noAutostart: !c.autostart,
    noWslConfig: true,
    noProxy: false,
    skipSmokeTest: !c.test,
    test: c.test,
    upgrade: false,
    force: false,
  };
}

/** The engine stage is part of it only for the TCP listener, which is a setting of dockerd. */
export function toolsStages(c: ToolsChoices): string[] {
  return [...(c.tcp ? ["engine"] : []), "cli", "proxy", "windows", "verify"];
}
