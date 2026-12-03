import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ServiceCard, { ServiceSettingsPatch } from "./ServiceCard";
import type { ServiceStatus } from "../types";

vi.mock("../i18n/I18nContext", () => ({
  useI18n: () => ({
    language: "en",
    setLanguage: vi.fn(),
    t: (key: string) => key,
  }),
}));

const baseService: ServiceStatus = {
  name: "wiki",
  host: "wiki.example.com",
  containers: ["wiki-app"],
  mode: "on_demand",
  enabled: true,
  running: true,
  lastActivity: new Date().toISOString(),
  idleTimeout: "10m0s",
  startupTimeout: "30s",
  targetUrl: "http://wiki:8080",
  healthPath: "/",
  skipProxyCheck: false,
};

const renderCard = (service: ServiceStatus = baseService) => {
  const onSaveSettings = vi.fn(async (_svc: ServiceStatus, _patch: ServiceSettingsPatch) => ({ ok: true }));
  const utils = render(
    <ServiceCard
      service={service}
      isEditing
      onToggleEditing={() => {}}
      saving={false}
      onSaveSettings={onSaveSettings}
      onStart={() => {}}
      onStop={() => {}}
      onDelete={() => {}}
      formatLastActivity={() => "just now"}
      availableContainers={["other-app"]}
      cardIndex={0}
      columnIndex={0}
      columnCount={1}
    />,
  );
  return { ...utils, onSaveSettings };
};

beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ status: "healthy" }),
      text: async () => "",
    })),
  );
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

describe("ServiceCard settings", () => {
  it("does not save anything while the user is typing", async () => {
    const { onSaveSettings } = renderCard();

    const hostInput = screen.getByDisplayValue("wiki.example.com");
    fireEvent.change(hostInput, { target: { value: "wiki2.example.com" } });

    // Give any effect a chance to run.
    await new Promise((resolve) => setTimeout(resolve, 50));

    expect(onSaveSettings).not.toHaveBeenCalled();
    expect(hostInput).toHaveValue("wiki2.example.com");
  });

  it("sends every pending change in one request when Apply is pressed", async () => {
    const { onSaveSettings } = renderCard();

    fireEvent.change(screen.getByDisplayValue("wiki.example.com"), {
      target: { value: "wiki2.example.com" },
    });
    fireEvent.change(screen.getByDisplayValue("10m0s"), {
      target: { value: "15m" },
    });

    const applyButton = screen.getByRole("button", { name: "serviceCard.apply" });
    expect(applyButton).toBeEnabled();
    fireEvent.click(applyButton);

    await waitFor(() => expect(onSaveSettings).toHaveBeenCalledTimes(1));
    const [, patch] = onSaveSettings.mock.calls[0];
    expect(patch).toMatchObject({ host: "wiki2.example.com", idleTimeout: "15m" });
    expect(Object.keys(patch).sort()).toEqual(["host", "idleTimeout"]);
  });

  it("discards pending changes without saving", async () => {
    const { onSaveSettings } = renderCard();

    fireEvent.change(screen.getByDisplayValue("wiki.example.com"), {
      target: { value: "wrong.example.com" },
    });

    fireEvent.click(screen.getByRole("button", { name: "serviceCard.discard" }));

    expect(screen.getByDisplayValue("wiki.example.com")).toBeInTheDocument();
    expect(onSaveSettings).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "serviceCard.apply" })).toBeDisabled();
  });

  it("validates host and target before saving", async () => {
    const { onSaveSettings } = renderCard();

    fireEvent.change(screen.getByDisplayValue("wiki.example.com"), {
      target: { value: "not a host" },
    });
    fireEvent.click(screen.getByRole("button", { name: "serviceCard.apply" }));

    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(onSaveSettings).not.toHaveBeenCalled();
  });

  it("shows the backend error when saving is rejected", async () => {
    const onSaveSettings = vi.fn(async (_svc: ServiceStatus, _patch: ServiceSettingsPatch) => ({
      ok: false,
      error: 'container "app-1" already used by service "other"',
    }));
    render(
      <ServiceCard
        service={baseService}
        isEditing
        onToggleEditing={() => {}}
        saving={false}
        onSaveSettings={onSaveSettings}
        onStart={() => {}}
        onStop={() => {}}
        onDelete={() => {}}
        formatLastActivity={() => "just now"}
        availableContainers={[]}
        cardIndex={0}
        columnIndex={0}
        columnCount={1}
      />,
    );

    fireEvent.change(screen.getByDisplayValue("10m0s"), { target: { value: "15m" } });
    fireEvent.click(screen.getByRole("button", { name: "serviceCard.apply" }));

    expect(
      await screen.findByText('container "app-1" already used by service "other"'),
    ).toBeInTheDocument();
  });

  it("does not overwrite unsaved edits when fresh data arrives", async () => {
    const { rerender, onSaveSettings } = (() => {
      const onSaveSettings = vi.fn(async (_svc: ServiceStatus, _patch: ServiceSettingsPatch) => ({ ok: true }));
      const utils = render(
        <ServiceCard
          service={baseService}
          isEditing
          onToggleEditing={() => {}}
          saving={false}
          onSaveSettings={onSaveSettings}
          onStart={() => {}}
          onStop={() => {}}
          onDelete={() => {}}
          formatLastActivity={() => "just now"}
          availableContainers={[]}
          cardIndex={0}
          columnIndex={0}
          columnCount={1}
        />,
      );
      return { ...utils, onSaveSettings };
    })();

    const hostInput = screen.getByDisplayValue("wiki.example.com");
    fireEvent.change(hostInput, { target: { value: "draft.example.com" } });

    // 10s polling returns the old value in a brand new object.
    rerender(
      <ServiceCard
        service={{ ...baseService, lastActivity: new Date().toISOString() }}
        isEditing
        onToggleEditing={() => {}}
        saving={false}
        onSaveSettings={onSaveSettings}
        onStart={() => {}}
        onStop={() => {}}
        onDelete={() => {}}
        formatLastActivity={() => "just now"}
        availableContainers={[]}
        cardIndex={0}
        columnIndex={0}
        columnCount={1}
      />,
    );

    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByDisplayValue("draft.example.com")).toBeInTheDocument();
  });

  it("shows a neutral authentication gate instead of a proxy error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({
        ok: true,
        json: async () => ({ status: "gated", error: "redirected to idp.example.com" }),
        text: async () => "",
      })),
    );

    const { container } = renderCard();

    await waitFor(() => {
      expect(container.querySelector(".proxy-warning-icon-neutral")).not.toBeNull();
    });
    expect(container.querySelector(".status-proxy-error")).toBeNull();
  });

  it("links the gated tooltip to the README section", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({
        ok: true,
        json: async () => ({ status: "gated", error: "redirected to idp.example.com" }),
        text: async () => "",
      })),
    );

    const { container } = renderCard();

    await waitFor(() => {
      expect(container.querySelector(".proxy-warning-link")).not.toBeNull();
    });
    const link = container.querySelector(".proxy-warning-link") as HTMLAnchorElement;
    expect(link.href).toContain("#services-behind-an-authentication-proxy");
    expect(link.rel).toContain("noopener");
  });
});
