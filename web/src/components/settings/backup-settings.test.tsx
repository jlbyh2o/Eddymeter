import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { BackupSettings } from "./backup-settings";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderBackup() {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <BackupSettings />
    </QueryClientProvider>,
  );
  return screen.getByRole("form", { name: "Download a backup" });
}

function type(form: HTMLElement, label: string, value: string) {
  fireEvent.change(within(form).getByLabelText(label), { target: { value } });
}

describe("BackupSettings", () => {
  it("warns that the backup is sensitive", () => {
    const form = renderBackup();
    expect(within(form).getByText(/The backup is sensitive/)).toBeInTheDocument();
    expect(within(form).getByText(/Password hashes, two-factor keys/)).toBeInTheDocument();
  });

  it("checks the passphrase before asking the server", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const form = renderBackup();

    type(form, "Passphrase", "short");
    type(form, "Confirm passphrase", "short");
    fireEvent.click(within(form).getByRole("button", { name: "Download backup" }));
    expect(await within(form).findByText(/at least 12 characters/)).toBeInTheDocument();

    type(form, "Passphrase", "a long passphrase");
    type(form, "Confirm passphrase", "a long passphrase!");
    fireEvent.click(within(form).getByRole("button", { name: "Download backup" }));
    expect(await within(form).findByText("The passphrases don't match.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("downloads the backup", async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response('{"format":"flowalyzer-config-backup"}', {
          headers: {
            "Content-Type": "application/json",
            "Content-Disposition": 'attachment; filename="flowalyzer-backup-2026-06-01.json"',
          },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const createObjectURL = vi.fn(() => "blob:backup");
    const saved = { createObjectURL: URL.createObjectURL, revokeObjectURL: URL.revokeObjectURL };
    Object.assign(URL, { createObjectURL, revokeObjectURL: vi.fn() });
    onTestFinished(() => {
      Object.assign(URL, saved);
    });
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      expect(this.download).toBe("flowalyzer-backup-2026-06-01.json");
      expect(this.href).toBe("blob:backup");
    });
    const form = renderBackup();

    type(form, "Passphrase", "a long passphrase");
    type(form, "Confirm passphrase", "a long passphrase");
    fireEvent.click(within(form).getByRole("button", { name: "Download backup" }));

    expect(await within(form).findByText("Backup downloaded.")).toBeInTheDocument();
    expect(click).toHaveBeenCalledOnce();
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/backup",
      expect.objectContaining({ method: "POST", body: '{"passphrase":"a long passphrase"}' }),
    );
    // The passphrase isn't kept on the page.
    expect(within(form).getByLabelText("Passphrase")).toHaveValue("");
    click.mockRestore();
  });

  it("shows the server's error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          {
            error:
              "The SNMP credentials of device \"edge\" can't be decrypted with this server's encryption key.",
          },
          { status: 400 },
        ),
      ),
    );
    const form = renderBackup();
    type(form, "Passphrase", "a long passphrase");
    type(form, "Confirm passphrase", "a long passphrase");
    fireEvent.click(within(form).getByRole("button", { name: "Download backup" }));
    await waitFor(() =>
      expect(within(form).getByText(/SNMP credentials of device "edge"/)).toBeInTheDocument(),
    );
  });
});
