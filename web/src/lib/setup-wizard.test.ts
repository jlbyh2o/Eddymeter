import { describe, expect, it } from "vitest";
import {
  formatBytes,
  isSkippable,
  isStepId,
  nextStep,
  previousStep,
  resumeStep,
  type SetupProgress,
  stepStatus,
  unfinishedSetupMessage,
  updateSkipped,
  wizardSteps,
} from "./setup-wizard";

function progress(overrides: Partial<SetupProgress> = {}): SetupProgress {
  return { step: "", skipped: [], completed: false, completed_at: null, ...overrides };
}

describe("wizard steps", () => {
  it("has the eight steps in order", () => {
    expect(wizardSteps.map((s) => s.id)).toEqual([
      "welcome",
      "admin",
      "organization",
      "collection",
      "reference-data",
      "device",
      "interfaces",
      "done",
    ]);
  });

  it("moves forward and back", () => {
    expect(nextStep("welcome")).toBe("admin");
    expect(nextStep("interfaces")).toBe("done");
    expect(nextStep("done")).toBeNull();
    expect(previousStep("organization")).toBe("admin");
    expect(previousStep("welcome")).toBeNull();
  });

  it("lets only the device and interface steps be skipped", () => {
    expect(wizardSteps.filter((s) => isSkippable(s.id)).map((s) => s.id)).toEqual([
      "device",
      "interfaces",
    ]);
  });

  it("recognizes step names", () => {
    expect(isStepId("device")).toBe(true);
    expect(isStepId("restore")).toBe(false);
    expect(isStepId(undefined)).toBe(false);
  });
});

describe("resumeStep", () => {
  it("starts a new install at the welcome step", () => {
    expect(resumeStep({ signedIn: false, progress: null })).toBe("welcome");
    expect(resumeStep({ signedIn: false, progress: null, requested: "admin" })).toBe("admin");
    // Signed-in steps can't be opened before the admin account exists.
    expect(resumeStep({ signedIn: false, progress: null, requested: "device" })).toBe("welcome");
  });

  it("resumes at the saved step after a reload", () => {
    expect(resumeStep({ signedIn: true, progress: progress({ step: "device" }) })).toBe("device");
  });

  it("starts a signed-in admin at the organization step", () => {
    expect(resumeStep({ signedIn: true, progress: progress() })).toBe("organization");
    // The account steps are behind a signed-in admin.
    expect(resumeStep({ signedIn: true, progress: progress({ step: "admin" }) })).toBe(
      "organization",
    );
  });

  it("prefers the step in the address", () => {
    const saved = progress({ step: "done", completed: true, skipped: ["interfaces"] });
    expect(resumeStep({ signedIn: true, progress: saved, requested: "interfaces" })).toBe(
      "interfaces",
    );
    expect(resumeStep({ signedIn: true, progress: saved, requested: "welcome" })).toBe("welcome");
  });
});

describe("updateSkipped", () => {
  it("adds and removes steps in wizard order", () => {
    expect(updateSkipped([], "interfaces", true)).toEqual(["interfaces"]);
    expect(updateSkipped(["interfaces"], "device", true)).toEqual(["device", "interfaces"]);
    expect(updateSkipped(["device", "interfaces"], "device", true)).toEqual([
      "device",
      "interfaces",
    ]);
    expect(updateSkipped(["device", "interfaces"], "device", false)).toEqual(["interfaces"]);
    expect(updateSkipped([], "device", false)).toEqual([]);
  });
});

describe("stepStatus", () => {
  it("marks earlier steps done, skipped ones skipped, and later ones upcoming", () => {
    expect(stepStatus("organization", "device", [])).toBe("complete");
    expect(stepStatus("device", "device", [])).toBe("current");
    expect(stepStatus("device", "done", ["device"])).toBe("skipped");
    expect(stepStatus("interfaces", "device", [])).toBe("upcoming");
  });
});

describe("unfinishedSetupMessage", () => {
  it("describes the skipped steps", () => {
    expect(unfinishedSetupMessage([])).toBeNull();
    expect(unfinishedSetupMessage(["interfaces"])).toBe(
      "Setup isn't finished: confirm interface roles.",
    );
    expect(unfinishedSetupMessage(["device", "interfaces"])).toBe(
      "Setup isn't finished: add a device that sends flows and confirm interface roles.",
    );
  });
});

describe("formatBytes", () => {
  it("formats sizes like the server", () => {
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatBytes(4 * 1024 ** 3)).toBe("4 GiB");
    expect(formatBytes(16_706_031_616)).toBe("15.6 GiB");
    expect(formatBytes(200 * 1024 ** 3)).toBe("200 GiB");
  });
});
