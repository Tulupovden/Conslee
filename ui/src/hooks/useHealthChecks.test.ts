import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useProxyHealthCheck, useTargetHealthCheck } from "./useHealthChecks";
import type { ServiceStatus } from "../types";

const base: ServiceStatus = {
  name: "wiki",
  host: "wiki.example.com",
  containers: ["wiki-app"],
  mode: "on_demand",
  enabled: true,
  running: true,
  lastActivity: new Date().toISOString(),
  idleTimeout: "10m",
  startupTimeout: "30s",
  targetUrl: "http://wiki:8080",
  healthPath: "/",
  skipProxyCheck: false,
};

const respond = (payload: unknown) =>
  vi.fn(async () => ({
    ok: true,
    json: async () => payload,
    text: async () => "",
  }));

beforeEach(() => {
  vi.stubGlobal("fetch", respond({ status: "healthy" }));
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("useProxyHealthCheck", () => {
  it("skips the probe when the service opts out", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() =>
      useProxyHealthCheck({ ...base, skipProxyCheck: true }),
    );

    await waitFor(() => expect(result.current).toBe("skipped"));
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("reports a gated probe as gated, not unhealthy", async () => {
    vi.stubGlobal(
      "fetch",
      respond({ status: "gated", error: "redirected to idp.example.com" }),
    );

    const { result } = renderHook(() => useProxyHealthCheck(base));

    await waitFor(() => expect(result.current).toBe("gated"));
  });

  it("reports unhealthy when the probe request itself fails", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("network"); }));

    const { result } = renderHook(() => useProxyHealthCheck(base));

    await waitFor(() => expect(result.current).toBe("unhealthy"));
  });

  it("does not probe a disabled service", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() =>
      useProxyHealthCheck({ ...base, enabled: false }),
    );

    expect(result.current).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe("useTargetHealthCheck", () => {
  it("stays idle while the proxy layer is unhealthy", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() => useTargetHealthCheck(base, "unhealthy"));

    expect(result.current).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("checks the target when the proxy check is skipped", async () => {
    const fetchMock = respond({ status: "healthy" });
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() => useTargetHealthCheck(base, "skipped"));

    await waitFor(() => expect(result.current).toBe("healthy"));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/probes");
    expect(JSON.parse(String(init.body))).toMatchObject({ allowWake: true });
  });
});