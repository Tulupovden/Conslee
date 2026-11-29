import React, { useEffect, useMemo, useRef, useState } from "react";
import type { ServiceStatus } from "../types";
import { useI18n } from "../i18n/I18nContext";
import { isValidHost, isValidURL, isValidGoDuration } from "../utils/validation";
import CustomDropdown from "./CustomDropdown";
import { useProxyHealthCheck, useTargetHealthCheck } from "../hooks/useHealthChecks";
import { useCardGridColumns } from "../hooks/useCardGridColumns";

// Icon components
const ContainerIcon = () => (
  <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ display: "block" }}>
    <path d="M22 7.7c0-.6-.4-1.2-.8-1.5l-6.3-3.9a1.72 1.72 0 0 0-1.8 0L7.8 6.2c-.4.3-.8.9-.8 1.5v8.5c0 .6.4 1.2.8 1.5l6.3 3.9a1.72 1.72 0 0 0 1.8 0l6.3-3.9c.4-.3.8-.9.8-1.5Z"/>
    <path d="M12 22V12"/>
    <path d="m2 8 10 6 10-6"/>
    <path d="M7 5.1v6.4"/>
    <path d="M17 5.1v6.4"/>
  </svg>
);

const ClockIcon = () => (
  <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ display: "block" }}>
    <circle cx="12" cy="12" r="10"/>
    <polyline points="12 6 12 12 16 14"/>
  </svg>
);

const CalendarIcon = () => (
  <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ display: "block" }}>
    <rect width="18" height="18" x="3" y="4" rx="2" ry="2"/>
    <line x1="16" x2="16" y1="2" y2="6"/>
    <line x1="8" x2="8" y1="2" y2="6"/>
    <line x1="3" x2="21" y1="10" y2="10"/>
  </svg>
);

const TimerIcon = () => (
  <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ display: "block" }}>
    <line x1="10" x2="14" y1="2" y2="2"/>
    <line x1="12" x2="15" y1="14" y2="11"/>
    <circle cx="12" cy="14" r="8"/>
  </svg>
);

const ActivityIcon = () => (
  <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ display: "block" }}>
    <polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/>
  </svg>
);

// An authentication gate in front of Conslee is the one health-check state that
// needs an explanation, and the README section is what explains it (issue #8).
const AUTH_GATE_DOCS_URL =
  "https://github.com/Tulupovden/Conslee#services-behind-an-authentication-proxy";

const WEEK_DAY_KEYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] as const;
const ALL_WEEK_DAY_KEYS = WEEK_DAY_KEYS.slice();

export type ServiceSettingsPatch = {
  mode?: string;
  idleTimeout?: string;
  schedule?: { days?: string[]; start?: string; stop?: string };
  containers?: string[];
  targetUrl?: string;
  healthPath?: string;
  startupTimeout?: string;
  host?: string;
  enabled?: boolean;
  skipProxyCheck?: boolean;
};

export type SaveResult = { ok: boolean; error?: string };

type Props = {
  service: ServiceStatus;
  isEditing: boolean;
  onToggleEditing: () => void;
  saving: boolean;
  onSaveSettings: (svc: ServiceStatus, patch: ServiceSettingsPatch) => Promise<SaveResult>;
  onStart: (name: string) => void;
  onStop: (name: string) => void;
  onDelete: (name: string) => void;
  formatLastActivity: (iso: string) => string;
  availableContainers: string[];
  cardIndex: number;
  columnIndex: number;
  columnCount: number;
};

/**
 * Everything the settings panel edits lives here until the user presses
 * "Apply". Sending each keystroke to the server (the old behaviour) raced with
 * the 10s polling refresh and silently dropped edits.
 */
type Draft = {
  mode: string;
  host: string;
  targetUrl: string;
  containers: string[];
  idleTimeout: string;
  startupTimeout: string;
  healthPath: string;
  skipProxyCheck: boolean;
  days: string[];
  start: string;
  stop: string;
};

const draftFromService = (s: ServiceStatus): Draft => ({
  mode: s.mode || "on_demand",
  host: s.host || "",
  targetUrl: s.targetUrl || "",
  containers: s.containers ?? [],
  idleTimeout: s.idleTimeout || "0s",
  startupTimeout: s.startupTimeout || "30s",
  healthPath: s.healthPath || "",
  skipProxyCheck: !!s.skipProxyCheck,
  days: s.schedule?.days ?? [],
  start: s.schedule?.start ?? "",
  stop: s.schedule?.stop ?? "",
});

const sameDraft = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b);

const normalizeHealthPath = (path: string) => {
  const p = path.trim();
  if (!p) return "";
  return p.startsWith("/") ? p : `/${p}`;
};

const ServiceCard: React.FC<Props> = ({
  service,
  isEditing,
  onToggleEditing,
  saving,
  onSaveSettings,
  onStart,
  onStop,
  onDelete,
  formatLastActivity,
  availableContainers,
  cardIndex,
  columnIndex,
  columnCount,
}) => {
  const { t } = useI18n();

  const WEEK_DAYS = useMemo(
    () =>
      WEEK_DAY_KEYS.map((key) => ({
        key,
        label: t(`weekDays.${key}`),
      })),
    [t],
  );

  const serverDraft = useMemo(() => draftFromService(service), [service]);
  const [draft, setDraft] = useState<Draft>(serverDraft);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [validationError, setValidationError] = useState<string | null>(null);

  const dirty = useMemo(() => !sameDraft(draft, serverDraft), [draft, serverDraft]);
  const dirtyRef = useRef(dirty);

  useEffect(() => {
    dirtyRef.current = dirty;
  }, [dirty]);

  // Accept server-side changes only while the user has nothing unsaved,
  // otherwise a background refresh would wipe the edits in progress.
  const serverSig = useMemo(() => JSON.stringify(serverDraft), [serverDraft]);
  useEffect(() => {
    if (!dirtyRef.current) {
      setDraft(serverDraft);
    }
    setValidationError(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [serverSig, service.name]);

  useEffect(() => {
    setSaveError(null);
  }, [service.name]);

  const patchDraft = (patch: Partial<Draft>) =>
    setDraft((prev) => ({ ...prev, ...patch }));

  const proxyHealth = useProxyHealthCheck(service);
  const targetHealth = useTargetHealthCheck(service, proxyHealth);

  const [localEnabled, setLocalEnabled] = useState<boolean>(service.enabled);
  useEffect(() => {
    setLocalEnabled(service.enabled);
  }, [service.enabled]);

  const schedule = service.schedule;

  const isScheduleOnlyActual = service.mode === "schedule_only";
  const isBothActual = service.mode === "both";
  const isScheduleModeActual = isScheduleOnlyActual || isBothActual;

  const isScheduleOnlyEdit = draft.mode === "schedule_only";
  const isBothEdit = draft.mode === "both";
  const isScheduleModeEdit = isScheduleOnlyEdit || isBothEdit;

  const effectiveDays = draft.days.length > 0 ? draft.days : ALL_WEEK_DAY_KEYS;

  const hasScheduleInfo =
    !!schedule &&
    ((effectiveDays && effectiveDays.length > 0) ||
      !!schedule.start ||
      !!schedule.stop);

  const showScheduleTiles = isScheduleModeActual && hasScheduleInfo;

  const showIdleTile = !isScheduleOnlyActual;
  const showIdleField = !isScheduleOnlyEdit;

  const itemCount = useMemo(() => {
    let count = 1;
    if (showIdleTile) count++;
    if (showScheduleTiles) count += 2;
    count++;
    return count;
  }, [showIdleTile, showScheduleTiles]);

  const { cardRef, bodyRef } = useCardGridColumns(
    cardIndex,
    columnIndex,
    itemCount,
    columnCount,
  );

  const serviceDisabled = !localEnabled;
  const hostDisplay = service.host || "—";
  const targetDisplay = service.targetUrl || "—";

  const hasProxyIssue = proxyHealth === "unhealthy";
  const proxyGated = proxyHealth === "gated";
  const hasTargetIssue = !hasProxyIssue && targetHealth === "unhealthy";
  const targetGated = !hasProxyIssue && !hasTargetIssue && targetHealth === "gated";

  const statusBaseClass = service.running ? "status-running" : "status-stopped";
  const statusIssueClass = hasProxyIssue
    ? "status-proxy-error"
    : hasTargetIssue
      ? "status-target-error"
      : "";

  const proxyWarningTitle = t("serviceCard.proxyUnhealthyWarning", {
    host: service.host,
  });
  const targetWarningTitle = t("serviceCard.targetUnhealthyWarning", {
    target: targetDisplay,
  });
  const proxyGatedTitle = t("serviceCard.proxyGatedHint", {
    host: service.host,
  });
  const targetGatedTitle = t("serviceCard.targetGatedHint", {
    target: targetDisplay,
  });

  const statusTitle = hasProxyIssue
    ? proxyWarningTitle
    : hasTargetIssue
      ? targetWarningTitle
      : proxyGated
        ? proxyGatedTitle
        : targetGated
          ? targetGatedTitle
          : service.running
            ? t("serviceCard.running")
            : t("serviceCard.stopped");

  const toggleDay = (key: string) => {
    const current = new Set(effectiveDays);

    if (current.has(key)) {
      if (current.size === 1) return;
      current.delete(key);
    } else {
      current.add(key);
    }

    const newEffective = Array.from(current).sort(
      (a, b) =>
        ALL_WEEK_DAY_KEYS.indexOf(a as typeof WEEK_DAY_KEYS[number]) -
        ALL_WEEK_DAY_KEYS.indexOf(b as typeof WEEK_DAY_KEYS[number]),
    );

    // Storing all seven days is the same as storing none ("every day").
    const newStored = newEffective.length === ALL_WEEK_DAY_KEYS.length ? [] : newEffective;

    patchDraft({ days: newStored });
  };

  const handleToggleEnabled = async () => {
    if (saving) return;
    const next = !localEnabled;
    setLocalEnabled(next);
    const res = await onSaveSettings(service, { enabled: next });
    if (!res.ok) {
      setLocalEnabled(!next);
      setSaveError(res.error || t("serviceCard.saveFailed"));
    }
  };

  // Difference between the draft and what the server currently has.
  const buildPatch = (): ServiceSettingsPatch => {
    const patch: ServiceSettingsPatch = {};
    if (draft.mode !== serverDraft.mode) patch.mode = draft.mode;
    if (draft.host !== serverDraft.host) patch.host = draft.host.trim();
    if (draft.targetUrl !== serverDraft.targetUrl) patch.targetUrl = draft.targetUrl.trim();
    if (JSON.stringify(draft.containers) !== JSON.stringify(serverDraft.containers)) {
      patch.containers = draft.containers;
    }
    if (draft.idleTimeout !== serverDraft.idleTimeout) patch.idleTimeout = draft.idleTimeout.trim();
    if (draft.startupTimeout !== serverDraft.startupTimeout) {
      patch.startupTimeout = draft.startupTimeout.trim();
    }
    if (normalizeHealthPath(draft.healthPath) !== serverDraft.healthPath) {
      patch.healthPath = normalizeHealthPath(draft.healthPath);
    }
    if (draft.skipProxyCheck !== serverDraft.skipProxyCheck) {
      patch.skipProxyCheck = draft.skipProxyCheck;
    }
    const daysChanged = draft.days.join(",") !== serverDraft.days.join(",");
    if (daysChanged || draft.start !== serverDraft.start || draft.stop !== serverDraft.stop) {
      patch.schedule = { days: draft.days, start: draft.start.trim(), stop: draft.stop.trim() };
    }
    return patch;
  };

  const validate = (): string | null => {
    const host = draft.host.trim();
    const target = draft.targetUrl.trim();

    if (draft.mode !== "schedule_only") {
      if (!host) return t("createService.errors.hostRequired");
      if (!isValidHost(host)) return t("createService.errors.hostInvalid");
      if (!target) return t("createService.errors.targetRequired");
      if (!isValidURL(target)) return t("createService.errors.targetInvalid");
    } else {
      if (host && !isValidHost(host)) return t("createService.errors.hostInvalid");
      if (target && !isValidURL(target)) return t("createService.errors.targetInvalid");
    }
    if (!isValidGoDuration(draft.idleTimeout)) {
      return t("createService.errors.idleTimeoutInvalid");
    }
    if (!isValidGoDuration(draft.startupTimeout)) {
      return t("createService.errors.startupTimeoutInvalid");
    }
    return null;
  };

  const handleApply = async () => {
    const err = validate();
    if (err) {
      setValidationError(err);
      setSaveError(null);
      return;
    }
    setValidationError(null);

    const patch = buildPatch();
    if (Object.keys(patch).length === 0) {
      return;
    }

    const res = await onSaveSettings(service, patch);
    if (!res.ok) {
      setSaveError(res.error || t("serviceCard.saveFailed"));
    } else {
      setSaveError(null);
    }
  };

  const handleDiscard = () => {
    setDraft(serverDraft);
    setValidationError(null);
    setSaveError(null);
  };

  const fieldError = (value: string, kind: "host" | "url" | "duration") => {
    const v = value.trim();
    if (!v) return null;
    if (kind === "host") return isValidHost(v) ? null : t("createService.errors.hostInvalid");
    if (kind === "url") return isValidURL(v) ? null : t("createService.errors.targetInvalid");
    return isValidGoDuration(v) ? null : t("createService.errors.idleTimeoutInvalid");
  };

  const availableForSelect = availableContainers.filter(
    (name) => !draft.containers.includes(name),
  );

  return (
    <article
      ref={cardRef}
      className={`card ${isEditing ? "card-expanded" : "card-collapsed"} ${serviceDisabled ? "card-disabled" : ""}`}
    >
      <div className="card-header">
        <div>
          <div className="card-title">
            {service.name}
            <span
              className={`status-dot ${statusBaseClass} ${statusIssueClass}`}
              title={statusTitle}
            />
          </div>
          <div className="card-host">
            <span className="card-host-text">{hostDisplay}</span>
            {hasProxyIssue && (
              <span className="proxy-warning-group" role="presentation">
                <span
                  className="proxy-warning-icon"
                  role="img"
                  aria-label={t("serviceCard.proxyUnhealthy")}
                >
                  ⚠️
                </span>
                <span className="proxy-warning-popover">{proxyWarningTitle}</span>
              </span>
            )}
            {hasTargetIssue && (
              <span className="proxy-warning-group" role="presentation">
                <span
                  className="proxy-warning-icon"
                  role="img"
                  aria-label={t("serviceCard.targetUnhealthy")}
                >
                  ⚠️
                </span>
                <span className="proxy-warning-popover">{targetWarningTitle}</span>
              </span>
            )}
            {(proxyGated || targetGated) && (
              <span className="proxy-warning-group proxy-warning-group-neutral" role="presentation">
                {/* the icon doubles as a link into the documentation: the popover
                    itself cannot be clicked, it disappears as soon as the pointer
                    leaves the group */}
                <a
                  className="proxy-warning-icon proxy-warning-icon-neutral"
                  href={AUTH_GATE_DOCS_URL}
                  target="_blank"
                  rel="noopener noreferrer"
                  role="img"
                  aria-label={t("serviceCard.gated")}
                >
                  🔒
                </a>
                <span className="proxy-warning-popover">
                  {proxyGated ? proxyGatedTitle : targetGatedTitle}
                  <span className="proxy-warning-doc-hint">{t("serviceCard.gatedDocsHint")}</span>
                </span>
              </span>
            )}
          </div>
        </div>
        <div className="card-header-actions">
          <div
            className={`mode-badge mode-badge-compact ${serviceDisabled ? "mode-badge-disabled" : ""}`}
          >
            {service.mode === "on_demand" && t("serviceCard.modeOnDemand")}
            {service.mode === "schedule_only" && t("serviceCard.modeScheduleOnly")}
            {service.mode === "both" && t("serviceCard.modeBoth")}
          </div>
          <div
            className={`service-toggle ${serviceDisabled ? "service-toggle-disabled" : "service-toggle-enabled"}`}
            title={t("serviceCard.toggleHelp")}
          >
            <button
              type="button"
              className={`service-toggle-button ${serviceDisabled ? "service-toggle-button-off" : "service-toggle-button-on"}`}
              onClick={handleToggleEnabled}
              disabled={saving}
              aria-pressed={!serviceDisabled}
              aria-label={t("serviceCard.toggleHelp")}
            >
              <span className="service-toggle-thumb" />
            </button>
          </div>
        </div>
      </div>

      <div className="card-body" ref={bodyRef}>
        <div className="card-row">
          <span className="card-row-icon">
            <ContainerIcon />
          </span>
          <span className="label">{t("serviceCard.containers")}</span>
          <span className="value">
            {service.containers && service.containers.length
              ? service.containers.join(", ")
              : "—"}
          </span>
        </div>

        {showIdleTile && (
          <div className="card-row">
            <span className="card-row-icon">
              <TimerIcon />
            </span>
            <span className="label">{t("serviceCard.idleTimeout")}</span>
            <span className="value">{service.idleTimeout || "—"}</span>
          </div>
        )}

        {showScheduleTiles && schedule && (
          <>
            <div className="card-row">
              <span className="card-row-icon">
                <CalendarIcon />
              </span>
              <span className="label">{t("serviceCard.days")}</span>
              <span className="value">
                {schedule.days && schedule.days.length
                  ? schedule.days.join(", ")
                  : t("serviceCard.daily")}
              </span>
            </div>
            <div className="card-row">
              <span className="card-row-icon">
                <ClockIcon />
              </span>
              <span className="label">{t("serviceCard.timeWindow")}</span>
              <span className="value">
                {(() => {
                  const start = schedule.start || "";
                  const stop = schedule.stop || "";

                  if (!start && !stop) {
                    return t("serviceCard.roundTheClock");
                  }

                  if (start && stop && start === stop) {
                    return t("serviceCard.roundTheClock");
                  }

                  if (start && stop) {
                    return `${start} — ${stop}`;
                  }
                  if (start && !stop) {
                    return `${start} — 00:00`;
                  }
                  return `${t("serviceCard.until")} ${stop}`;
                })()}
              </span>
            </div>
          </>
        )}

        <div className="card-row">
          <span className="card-row-icon">
            <ActivityIcon />
          </span>
          <span className="label">{t("serviceCard.lastActivity")}</span>
          <span className="value">{formatLastActivity(service.lastActivity)}</span>
        </div>
      </div>

      <div className="card-footer">
        <button className="btn btn-ghost" onClick={onToggleEditing}>
          {isEditing ? t("serviceCard.hide") : t("serviceCard.settings")}
        </button>

        <button
          className={service.running ? "btn btn-secondary" : "btn btn-primary"}
          disabled={saving}
          onClick={() => (service.running ? onStop(service.name) : onStart(service.name))}
        >
          {service.running ? t("serviceCard.sleep") : t("serviceCard.wake")}
        </button>
      </div>

      <div
        className={`settings-panel ${isEditing ? "settings-panel-open" : "settings-panel-closed"}`}
      >
        <div className="settings-inner">
          <div className="settings-section">
            <div className="settings-section-title">
              {t("serviceCard.sections.modeAndAccess")}
            </div>

            <div className="settings-row">
              <label>{t("createService.mode")}</label>
              <CustomDropdown
                value={draft.mode}
                options={[
                  { value: "on_demand", label: t("createService.modeOnDemand") },
                  { value: "schedule_only", label: t("createService.modeScheduleOnly") },
                  { value: "both", label: t("createService.modeBoth") },
                ]}
                onChange={(value) => patchDraft({ mode: value })}
                disabled={saving}
              />
            </div>

            <div className="settings-row">
              <label>{t("createService.host")}</label>
              <input
                type="text"
                value={draft.host}
                onChange={(e) => patchDraft({ host: e.target.value })}
                disabled={saving}
                placeholder={isScheduleOnlyEdit ? t("serviceCard.hostOptional") : ""}
              />
              {fieldError(draft.host, "host") ? (
                <div className="settings-help error-text">{fieldError(draft.host, "host")}</div>
              ) : null}
            </div>

            <div className="settings-row">
              <label>{t("serviceCard.containers")}</label>
              <div className="containers-chips-edit">
                {draft.containers.map((name) => (
                  <span key={name} className="container-chip-selected">
                    <span className="container-chip-label">{name}</span>
                    <button
                      type="button"
                      className="container-chip-remove"
                      onClick={() =>
                        patchDraft({ containers: draft.containers.filter((c) => c !== name) })
                      }
                      disabled={saving}
                    >
                      ×
                    </button>
                  </span>
                ))}

                <CustomDropdown
                  value=""
                  options={availableForSelect.map((name) => ({ value: name, label: name }))}
                  onChange={(value) => {
                    if (!value) return;
                    patchDraft({ containers: [...draft.containers, value] });
                  }}
                  placeholder={
                    availableForSelect.length
                      ? t("serviceCard.addContainer")
                      : t("serviceCard.noContainersAvailable")
                  }
                  disabled={saving || availableForSelect.length === 0}
                />
              </div>
              <div className="settings-help">{t("serviceCard.containerHelp")}</div>
            </div>

            <div className="settings-row">
              <label>{t("createService.targetUrl")}</label>
              <input
                type="text"
                value={draft.targetUrl}
                onChange={(e) => patchDraft({ targetUrl: e.target.value })}
                disabled={saving}
                placeholder={isScheduleOnlyEdit ? t("serviceCard.targetOptional") : ""}
              />
              {fieldError(draft.targetUrl, "url") ? (
                <div className="settings-help error-text">{fieldError(draft.targetUrl, "url")}</div>
              ) : (
                <div className="settings-help">
                  {t("serviceCard.targetUrlHelp")}
                  <code> http://127.0.0.1:9980</code>.
                </div>
              )}
            </div>
          </div>

          <div className="settings-section">
            <div className="settings-section-title">{t("serviceCard.sections.timeouts")}</div>

            {showIdleField && (
              <div className="settings-row">
                <label>{t("serviceCard.idleTimeoutLabel")}</label>
                <input
                  type="text"
                  value={draft.idleTimeout}
                  onChange={(e) => patchDraft({ idleTimeout: e.target.value })}
                  disabled={saving}
                />
                {fieldError(draft.idleTimeout, "duration") ? (
                  <div className="settings-help error-text">
                    {t("createService.errors.idleTimeoutInvalid")}
                  </div>
                ) : (
                  <div className="settings-help">
                    {t("serviceCard.idleTimeoutHelp")}
                    <code> 1m</code>, <code>30s</code>, <code>1h30m</code>.
                  </div>
                )}
              </div>
            )}

            <div className="settings-row">
              <label>{t("serviceCard.startupTimeoutLabel")}</label>
              <input
                type="text"
                value={draft.startupTimeout}
                onChange={(e) => patchDraft({ startupTimeout: e.target.value })}
                disabled={saving}
              />
              {fieldError(draft.startupTimeout, "duration") ? (
                <div className="settings-help error-text">
                  {t("createService.errors.startupTimeoutInvalid")}
                </div>
              ) : (
                <div className="settings-help">
                  {t("serviceCard.startupTimeoutHelp")}
                  <code> 30s</code>, <code>2m</code>, <code>1m30s</code>.
                </div>
              )}
            </div>
          </div>

          {isScheduleModeEdit && (
            <div className="settings-section">
              <div className="settings-section-title">{t("serviceCard.sections.schedule")}</div>

              <div className="settings-row">
                <label>{t("createService.weekdays")}</label>
                <div className="weekdays-chips">
                  {WEEK_DAYS.map((d) => {
                    const active = effectiveDays.includes(d.key);
                    return (
                      <button
                        type="button"
                        key={d.key}
                        className={"weekday-chip" + (active ? " weekday-chip-active" : "")}
                        onClick={() => toggleDay(d.key)}
                        disabled={saving}
                      >
                        <span className="weekday-chip-dot" />
                        <span className="weekday-chip-label">{d.label}</span>
                      </button>
                    );
                  })}
                </div>
                <div className="settings-help">{t("serviceCard.weekdaysHelp")}</div>
              </div>

              <div className="settings-row">
                <label>{t("createService.timeWindow")}</label>
                <div className="settings-inline">
                  <input
                    type="time"
                    step={60 * 5}
                    value={draft.start}
                    onChange={(e) => patchDraft({ start: e.target.value })}
                    disabled={saving}
                  />
                  <span>—</span>
                  <input
                    type="time"
                    step={60 * 5}
                    value={draft.stop}
                    onChange={(e) => patchDraft({ stop: e.target.value })}
                    disabled={saving}
                  />
                </div>
                <div className="settings-help">{t("serviceCard.timeWindowHelp")}</div>
              </div>
            </div>
          )}

          {/* Health check */}
          <div className="settings-section">
            <div className="settings-section-title">
              {t("serviceCard.sections.healthCheck")}
            </div>

            <div className="settings-row">
              <label>{t("serviceCard.healthPathLabel")}</label>
              <input
                type="text"
                value={draft.healthPath}
                onChange={(e) => patchDraft({ healthPath: e.target.value })}
                disabled={saving}
              />
              <div className="settings-help">
                {t("serviceCard.healthPathHelp")}
                <code> /</code> {t("serviceCard.healthPathHelp2")} <code>/health</code>.{" "}
                {t("serviceCard.healthPathHelp3")}
              </div>
            </div>

            <div className="settings-row">
              <label className="settings-checkbox-label">
                <input
                  type="checkbox"
                  checked={draft.skipProxyCheck}
                  onChange={(e) => patchDraft({ skipProxyCheck: e.target.checked })}
                  disabled={saving}
                />
                <span>{t("serviceCard.skipProxyCheckLabel")}</span>
              </label>
              <div className="settings-help">{t("serviceCard.skipProxyCheckHelp")}</div>
            </div>
          </div>

          <div className="settings-actions">
            <span className="settings-dirty">
              {validationError || saveError
                ? <span className="error-text">{validationError || saveError}</span>
                : dirty
                  ? t("serviceCard.unsavedChanges")
                  : ""}
            </span>
            <button
              className="btn btn-ghost"
              onClick={handleDiscard}
              disabled={!dirty || saving}
            >
              {t("serviceCard.discard")}
            </button>
            <button
              className="btn btn-primary"
              onClick={handleApply}
              disabled={!dirty || saving}
            >
              {saving ? t("serviceCard.saving") : t("serviceCard.apply")}
            </button>
          </div>

          <div className="settings-row settings-row-danger">
            <button className="btn btn-danger" onClick={() => onDelete(service.name)}>
              {t("serviceCard.deleteService")}
            </button>
          </div>
        </div>
      </div>
    </article>
  );
};

export default ServiceCard;