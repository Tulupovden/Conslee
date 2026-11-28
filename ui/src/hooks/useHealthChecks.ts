import { useEffect, useState } from "react";
import type { ServiceStatus } from "../types";

const PROBE_INTERVAL_MS = 10000;

/**
 * healthy – the probe went through Conslee and reached the application
 * gated   – an authentication layer in front of Conslee answered the probe
 *           (redirect to an IdP or 401/403). Nothing is broken.
 * skipped – the check is disabled for this service
 */
export type HealthState = "healthy" | "gated" | "unhealthy" | "skipped";

type ProbePayload = {
  url: string;
  expectHost?: string;
  allowWake?: boolean;
  requireSignature?: boolean;
};

type ProbeResponse = {
  status: "healthy" | "gated" | "unhealthy";
  error?: string;
};

const performServerProbe = async (
  payload: ProbePayload,
  controllers: Set<AbortController>,
): Promise<ProbeResponse> => {
  const controller = new AbortController();
  controllers.add(controller);

  try {
    const response = await fetch("/api/probes", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
      },
      body: JSON.stringify(payload),
      signal: controller.signal,
    });

    if (!response.ok) {
      return { status: "unhealthy", error: `HTTP ${response.status}` };
    }

    const data = (await response.json()) as ProbeResponse;
    if (data.status === "healthy" || data.status === "gated") {
      return data;
    }
    return { status: "unhealthy", error: data.error };
  } catch {
    return { status: "unhealthy" };
  } finally {
    controllers.delete(controller);
  }
};

/**
 * Custom hook for checking proxy health (nginx/apache -> Conslee -> app)
 */
export function useProxyHealthCheck(service: ServiceStatus): HealthState | null {
  const [proxyHealth, setProxyHealth] = useState<HealthState | null>(null);

  useEffect(() => {
    if (!service.enabled) {
      setProxyHealth(null);
      return;
    }

    if (service.skipProxyCheck) {
      setProxyHealth("skipped");
      return;
    }

    const host = (service.host || "").trim();
    const target = (service.targetUrl || "").trim();

    if (!host || !target) {
      setProxyHealth(null);
      return;
    }

    let cancelled = false;
    const controllers = new Set<AbortController>();
    const protocol = window.location.protocol === "https:" ? "https:" : "http:";
    const healthPath = (service.healthPath || "").trim();
    const normalizedPath = healthPath
      ? healthPath.startsWith("/")
        ? healthPath
        : `/${healthPath}`
      : "/";
    const url = `${protocol}//${host}${normalizedPath}`;
    const expectHost = host.toLowerCase();

    const runProxyCheck = async () => {
      const result = await performServerProbe(
        {
          url,
          expectHost,
          allowWake: false,
          requireSignature: true,
        },
        controllers,
      );
      if (!cancelled) {
        setProxyHealth(result.status);
      }
    };

    runProxyCheck();
    const intervalId = window.setInterval(runProxyCheck, PROBE_INTERVAL_MS);

    return () => {
      cancelled = true;
      controllers.forEach((controller) => controller.abort());
      window.clearInterval(intervalId);
    };
  }, [
    service.enabled,
    service.host,
    service.targetUrl,
    service.healthPath,
    service.skipProxyCheck,
  ]);

  return proxyHealth;
}

/**
 * Custom hook for checking target health (Conslee -> container)
 */
export function useTargetHealthCheck(
  service: ServiceStatus,
  proxyHealth: HealthState | null,
): HealthState | null {
  const [targetHealth, setTargetHealth] = useState<HealthState | null>(null);

  useEffect(() => {
    if (!service.enabled) {
      setTargetHealth(null);
      return;
    }

    if (!service.running) {
      setTargetHealth(null);
      return;
    }

    // The target only makes sense to check once the outer chain is known to be
    // fine — either Conslee is in the chain, or the check is explicitly skipped.
    if (proxyHealth !== "healthy" && proxyHealth !== "skipped") {
      setTargetHealth(null);
      return;
    }

    const host = (service.host || "").trim();
    const baseTarget = (service.targetUrl || "").trim();

    if (!host || !baseTarget) {
      setTargetHealth(null);
      return;
    }

    let targetToCheck = baseTarget;
    try {
      const baseUrl = new URL(baseTarget);
      const healthPath = (service.healthPath || "").trim();
      if (healthPath) {
        targetToCheck = new URL(
          healthPath.startsWith("/") ? healthPath : `/${healthPath}`,
          baseUrl,
        ).toString();
      } else {
        targetToCheck = baseUrl.toString();
      }
    } catch {
      targetToCheck = baseTarget;
    }

    let cancelled = false;
    const controllers = new Set<AbortController>();
    let expectHost = "";
    try {
      expectHost = new URL(targetToCheck).host.toLowerCase();
    } catch {
      expectHost = "";
    }

    const runTargetCheck = async () => {
      const result = await performServerProbe(
        {
          url: targetToCheck,
          expectHost,
          allowWake: true,
        },
        controllers,
      );
      if (!cancelled) {
        setTargetHealth(result.status);
      }
    };

    runTargetCheck();
    const intervalId = window.setInterval(runTargetCheck, PROBE_INTERVAL_MS);

    return () => {
      cancelled = true;
      controllers.forEach((controller) => controller.abort());
      window.clearInterval(intervalId);
    };
  }, [
    service.enabled,
    service.running,
    service.targetUrl,
    service.healthPath,
    service.host,
    proxyHealth,
  ]);

  return targetHealth;
}