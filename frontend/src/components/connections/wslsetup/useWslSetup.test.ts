import { describe, expect, it } from "vitest";
import { WSLSetupStageState, type WSLSetupPlan, type WSLSetupStage } from "@bindings/model";
import { currentStage, DEFAULT_CHOICES, DEFAULT_TOOLS, engineOptions, linuxUserError, setupNext, stageTone, toolsOptions, toolsStages } from "./useWslSetup";

const stage = (id: string, state: WSLSetupStageState, extra: Partial<WSLSetupStage> = {}): WSLSetupStage => ({
  id, title: id, state, detail: `${id} detail`, needsAdmin: false, needsReboot: false, steps: [], warnings: [], ...extra,
});
const plan = (stages: WSLSetupStage[], rebootPending = false): WSLSetupPlan => ({ distro: "Debian", stages, nothingToDo: false, rebootPending });
const { WSLSetupDone: done, WSLSetupTodo: todo, WSLSetupBlocked: blocked, WSLSetupSkipped: skipped } = WSLSetupStageState;

describe("setupNext", () => {
  it("installs WSL first, and only that needs administrator rights and a restart", () => {
    const p = plan([stage("wsl", todo, { needsAdmin: true, needsReboot: true }), stage("wslconfig", blocked), stage("distro", blocked), stage("engine", blocked)]);
    expect(setupNext(p)).toEqual({ kind: "run", label: "Install WSL", admin: true });
  });

  it("waits for the restart once WSL was installed, whatever the stages say", () => {
    expect(setupNext(plan([stage("wsl", done), stage("distro", todo)], true))).toEqual({ kind: "restart" });
  });

  it("sets up the rest without administrator rights", () => {
    const p = plan([stage("wsl", done), stage("wslconfig", skipped), stage("distro", todo), stage("engine", todo)]);
    expect(setupNext(p)).toEqual({ kind: "run", label: "Set up Docker", admin: false });
  });

  it("has nothing to run when every stage is done or skipped", () => {
    expect(setupNext(plan([stage("wsl", done), stage("wslconfig", skipped), stage("distro", done), stage("engine", done)]))).toEqual({ kind: "done" });
  });

  it("says why when the only work left cannot run", () => {
    const p = plan([stage("wsl", done), stage("distro", done), stage("engine", blocked, { detail: "Port 2375 is in use." })]);
    expect(setupNext(p)).toEqual({ kind: "blocked", reason: "Port 2375 is in use." });
  });

  it("is loading without a plan", () => {
    expect(setupNext(undefined)).toEqual({ kind: "loading" });
  });
});

describe("engineOptions", () => {
  it("asks for nothing on the Windows side and no TCP listener", () => {
    expect(engineOptions(DEFAULT_CHOICES)).toMatchObject({ distro: "Debian", linuxUser: "debian", port: 0, noProxy: true, noAutostart: true, skipSmokeTest: true, noWslConfig: false });
    expect(engineOptions({ linuxUser: "", wslConfig: false })).toMatchObject({ linuxUser: "", noWslConfig: true });
  });
});

describe("linuxUserError", () => {
  it("accepts an empty name and ordinary names, and rejects root and odd ones", () => {
    expect(linuxUserError("")).toBeNull();
    expect(linuxUserError("debian")).toBeNull();
    expect(linuxUserError("dev_user-2")).toBeNull();
    expect(linuxUserError("root")).toMatch(/root/);
    expect(linuxUserError("Admin")).not.toBeNull();
    expect(linuxUserError("a b")).not.toBeNull();
  });
});

describe("currentStage", () => {
  it("reads the last stage marker", () => {
    expect(currentStage(["==> WSL", "WSL is installed", "==> Docker Engine inside Debian", "[1/9] Refresh package lists", "  ==> not a marker"])).toBe("Docker Engine inside Debian");
    expect(currentStage(["starting"])).toBeNull();
  });
});

describe("stageTone", () => {
  it("marks a finished stage with warnings, and a blocked one, for attention", () => {
    expect(stageTone(stage("wsl", done))).toBe("ok");
    expect(stageTone(stage("wslconfig", done, { warnings: ["networkingMode=mirrored is not set."] }))).toBe("warn");
    expect(stageTone(stage("engine", blocked))).toBe("warn");
    expect(stageTone(stage("distro", todo))).toBe("none");
    expect(stageTone(stage("wslconfig", skipped))).toBe("none");
  });
});

describe("toolsOptions and toolsStages", () => {
  it("by default touches only the Windows side: no TCP listener, no engine stage, no smoke tests, no users, no .wslconfig", () => {
    expect(toolsOptions("Ubuntu", DEFAULT_TOOLS)).toEqual({
      distro: "Ubuntu", linuxUser: "", port: 0, noAutostart: false, noWslConfig: true, noProxy: false, skipSmokeTest: true, test: false, upgrade: false, force: false,
    });
    expect(toolsStages(DEFAULT_TOOLS)).toEqual(["cli", "proxy", "windows", "verify"]);
  });

  it("adds the engine stage and the port only for the TCP listener", () => {
    const c = { ...DEFAULT_TOOLS, tcp: true };
    expect(toolsOptions("Debian", c).port).toBe(2375);
    expect(toolsStages(c)).toEqual(["engine", "cli", "proxy", "windows", "verify"]);
  });

  it("runs the tests only when asked, and leaves login entries out when unticked", () => {
    expect(toolsOptions("Debian", { autostart: false, tcp: false, test: true })).toMatchObject({ noAutostart: true, skipSmokeTest: false, test: true });
  });
});
