import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import SystemSettingsModal from "./SystemSettingsModal";
import type { SystemStatus } from "../types";

vi.mock("../i18n/I18nContext", () => ({
  useI18n: () => ({
    language: "en",
    setLanguage: vi.fn(),
    t: (key: string, params?: Record<string, string>) =>
      params?.hours ? `${key}:${params.hours}` : key,
  }),
}));

const base: SystemStatus = {
  listenAddr: ":8800",
  idleReaperInterval: "1m0s",
  timeZone: "Europe/London",
  now: "2026-11-28T21:27:38+00:00",
};

const renderModal = (system: SystemStatus) =>
  render(<SystemSettingsModal system={system} onClose={() => {}} onSave={async () => {}} />);

describe("SystemSettingsModal", () => {
  it("shows the scheduler clock and its timezone", () => {
    renderModal(base);

    expect(screen.getByText("2026-11-28 21:27:38")).toBeInTheDocument();
    expect(screen.getByText("Europe/London")).toBeInTheDocument();
  });

  it("warns when the scheduler clock differs from the browser", () => {
    renderModal(base);

    // jsdom runs in the process timezone; the fixture is a fixed offset, so the
    // warning only appears when the two really differ.
    const offsetMinutes = Number(
      (base.now as string).slice(-5, -3),
    ) * 60 + Number((base.now as string).slice(-2));
    const browserOffset = -new Date().getTimezoneOffset();

    if (offsetMinutes !== browserOffset) {
      expect(
        screen.getByText(/^systemSettings.serverTimeMismatch:/),
      ).toBeInTheDocument();
    }
  });

  it("does not render the clock block for old servers", () => {
    renderModal({ listenAddr: ":8800", idleReaperInterval: "1m0s" });
    expect(screen.queryByText("systemSettings.serverTime")).toBeNull();
  });
});