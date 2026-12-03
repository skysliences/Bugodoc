import { CloudUpload, LoaderCircle, Save } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Input } from "../../components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../../components/ui/select";
import { showToast } from "../../components/ui/toast";
import type { AdminBackupChannel, AdminBackupSettings, AdminBackupSettingsInput, DataGateway } from "../../data-access";
import { formatError } from "../../editor/status-utils";
import { AdminPageCard } from "../components/AdminPageLayout";

const channels = {
  oss: "阿里云 OSS",
  cos: "腾讯云 COS",
  ctfile: "城通网盘"
} satisfies Record<AdminBackupChannel, string>;

const statusLabels = {
  running: "备份中",
  succeeded: "上传成功",
  failed: "备份失败"
} satisfies Record<NonNullable<AdminBackupSettings["status"]>["state"], string>;

function createDraft(settings: AdminBackupSettings): AdminBackupSettingsInput {
  const { enabled, time, timeZone, destination } = settings;
  const { channel, region, bucket, prefix, folderId } = destination;
  return { enabled, time, timeZone, destination: { channel, region, bucket, prefix, folderId } };
}

function formatBackupTime(value: string, timeZone: string): string {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) {
    return "—";
  }
  try {
    return new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "medium", timeZone }).format(date);
  } catch {
    return date.toISOString();
  }
}

export function AdminBackupPage({ dataGateway }: { dataGateway: DataGateway }) {
  const [settings, setSettings] = useState<AdminBackupSettings | null>(null);
  const [draft, setDraft] = useState<AdminBackupSettingsInput | null>(null);
  const [loadError, setLoadError] = useState("");
  const [loadAttempt, setLoadAttempt] = useState(0);
  const [pending, setPending] = useState<"save" | "run" | null>(null);
  const [statusUnavailable, setStatusUnavailable] = useState(false);
  const running = settings?.status?.state === "running";
  const loaded = settings !== null;

  useEffect(() => {
    let active = true;
    void dataGateway.admin.getBackupSettings().then((result) => {
      if (active) {
        setSettings(result);
        setDraft(createDraft(result));
      }
    }).catch((error: unknown) => {
      if (active) {
        setLoadError(formatError(error));
      }
    });
    return () => { active = false; };
  }, [dataGateway.admin, loadAttempt]);

  useEffect(() => {
    if (!loaded || pending) {
      return;
    }

    // 刷新执行状态时保留正在编辑的配置，并等待当前请求结束后再安排下一次刷新。
    let active = true;
    let timer: number;
    const refreshStatus = async () => {
      try {
        const result = await dataGateway.admin.getBackupSettings();
        if (active) {
          setStatusUnavailable(false);
          setSettings((previous) => previous && { ...previous, status: result.status, nextRunAt: result.nextRunAt });
        }
      } catch {
        if (active) {
          setStatusUnavailable(true);
        }
      } finally {
        if (active) {
          timer = window.setTimeout(() => void refreshStatus(), running ? 2_000 : 10_000);
        }
      }
    };
    timer = window.setTimeout(() => void refreshStatus(), running ? 2_000 : 10_000);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [dataGateway.admin, loaded, pending, running]);

  if (!settings || !draft) {
    return (
      <AdminPageCard>
        {loadError ? (
          <div className="space-y-3">
            <p role="alert" className="text-sm text-rose-700">无法加载备份配置。{loadError}</p>
            <Button type="button" size="sm" variant="outline" onClick={() => {
              setLoadError("");
              setLoadAttempt((previous) => previous + 1);
            }}>重新加载</Button>
          </div>
        ) : (
          <p role="status" className="flex items-center gap-2 text-sm text-slate-600">
            <LoaderCircle size={16} className="animate-spin" /> 正在加载备份配置
          </p>
        )}
      </AdminPageCard>
    );
  }

  const { destination } = draft;
  const savedDestination = settings.destination;
  const savedDraft = createDraft(settings);
  const status = settings.status;
  const dirty = JSON.stringify(draft) !== JSON.stringify(savedDraft);
  const sameChannel = destination.channel === savedDestination.channel;
  const accessKeyConfigured = sameChannel && savedDestination.accessKeyConfigured;
  const secretConfigured = sameChannel && savedDestination.secretConfigured;
  const destinationReady = savedDestination.secretConfigured && (savedDestination.channel === "ctfile" ||
    Boolean(savedDestination.accessKeyConfigured && savedDestination.region && savedDestination.bucket));
  const isCTFile = destination.channel === "ctfile";
  const isCOS = destination.channel === "cos";

  function setDestination(patch: Partial<AdminBackupSettingsInput["destination"]>) {
    setDraft((current) => current && { ...current, destination: { ...current.destination, ...patch } });
  }

  function selectChannel(channel: AdminBackupChannel) {
    setDraft((current) => current && {
      ...current,
      destination: channel === savedDestination.channel ? savedDraft.destination : { channel }
    });
  }

  async function saveSettings(event: FormEvent<HTMLFormElement>, input: AdminBackupSettingsInput) {
    event.preventDefault();
    if (!dirty || pending) {
      return;
    }
    setPending("save");
    try {
      const result = await dataGateway.admin.updateBackupSettings(input);
      setSettings(result);
      setDraft(createDraft(result));
      setStatusUnavailable(false);
      showToast("备份配置已保存", "success");
    } catch (error) {
      showToast(`保存备份配置失败。${formatError(error)}`, "error");
    } finally {
      setPending(null);
    }
  }

  async function runBackup() {
    if (!destinationReady || dirty || pending || running) {
      return;
    }
    setPending("run");
    try {
      const result = await dataGateway.admin.runBackup();
      setSettings(result);
      setDraft(createDraft(result));
      setStatusUnavailable(false);
      showToast("已启动全量备份", "success");
    } catch (error) {
      showToast(`无法启动备份。${formatError(error)}`, "error");
    } finally {
      setPending(null);
    }
  }

  return (
    <AdminPageCard contentClassName="px-0 sm:px-2">
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(280px,1fr)]">
        <form className="min-w-0 space-y-4" onSubmit={(event) => void saveSettings(event, draft)} autoComplete="off">
          <fieldset disabled={pending !== null} className="min-w-0 space-y-4 rounded-lg border border-slate-200 p-4 sm:p-5">
            <legend className="sr-only">定时计划</legend>
            <h3 aria-hidden="true" className="text-sm font-semibold text-slate-900">定时计划</h3>
            <label className="flex w-fit items-center gap-2 text-sm text-slate-700">
              <Checkbox
                checked={draft.enabled}
                onCheckedChange={(checked) => setDraft({ ...draft, enabled: checked === true })}
              />
              启用每日自动备份
            </label>
            <div className="grid gap-4 sm:grid-cols-2">
              <label className="space-y-1.5 text-sm font-medium text-slate-700">
                <span>每日运行时间</span>
                <Input
                  type="time"
                  required
                  value={draft.time}
                  onChange={(event) => setDraft({ ...draft, time: event.target.value })}
                />
              </label>
              <label className="space-y-1.5 text-sm font-medium text-slate-700">
                <span>时区</span>
                <Input
                  required
                  maxLength={100}
                  placeholder="Asia/Shanghai"
                  value={draft.timeZone}
                  onChange={(event) => setDraft({ ...draft, timeZone: event.target.value })}
                />
              </label>
            </div>
          </fieldset>

          <fieldset disabled={pending !== null} className="min-w-0 space-y-4 rounded-lg border border-slate-200 p-4 sm:p-5">
            <legend className="sr-only">备份渠道</legend>
            <h3 aria-hidden="true" className="text-sm font-semibold text-slate-900">备份渠道</h3>
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5 text-sm font-medium text-slate-700 sm:col-span-2">
                <label htmlFor="backup-channel">存储服务</label>
                <Select
                  value={destination.channel}
                  onValueChange={(value) => selectChannel(value as AdminBackupChannel)}
                  disabled={pending !== null}
                >
                  <SelectTrigger id="backup-channel" className="w-full sm:w-64">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {Object.entries(channels).map(([channel, label]) => (
                      <SelectItem key={channel} value={channel}>{label}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              {isCTFile ? (
                <>
                  <div className="space-y-1.5 text-sm font-medium text-slate-700">
                    <label htmlFor="backup-ctfile-token">Session Token</label>
                    <Input
                      id="backup-ctfile-token"
                      type="password"
                      autoComplete="new-password"
                      required={draft.enabled && !secretConfigured}
                      placeholder={secretConfigured ? "已保存，留空沿用" : undefined}
                      aria-describedby="backup-ctfile-token-hint"
                      value={destination.sessionToken ?? ""}
                      onChange={(event) => setDestination({ sessionToken: event.target.value || undefined })}
                    />
                    <span id="backup-ctfile-token-hint" className="block text-xs font-normal text-slate-500">
                      在城通网盘「开放接口登录密钥管理」中获取。
                    </span>
                  </div>
                  <div className="space-y-1.5 text-sm font-medium text-slate-700">
                    <label htmlFor="backup-ctfile-folder">目录 ID（可选）</label>
                    <Input
                      id="backup-ctfile-folder"
                      pattern="d?[0-9]+"
                      placeholder="留空使用根目录"
                      aria-describedby="backup-ctfile-folder-hint"
                      value={destination.folderId ?? ""}
                      onChange={(event) => setDestination({ folderId: event.target.value || undefined })}
                    />
                    <span id="backup-ctfile-folder-hint" className="block text-xs font-normal text-slate-500">
                      请使用未共享的目录保存备份文件。
                    </span>
                  </div>
                </>
              ) : (
                <>
                  <label className="space-y-1.5 text-sm font-medium text-slate-700">
                    <span>地域</span>
                    <Input
                      required={draft.enabled}
                      placeholder={isCOS ? "例如 ap-guangzhou" : "例如 cn-hangzhou"}
                      value={destination.region ?? ""}
                      onChange={(event) => setDestination({ region: event.target.value || undefined })}
                    />
                  </label>
                  <label className="space-y-1.5 text-sm font-medium text-slate-700">
                    <span>存储桶</span>
                    <Input
                      required={draft.enabled}
                      placeholder={isCOS ? "例如 backups-1250000000" : "例如 bugodoc-backups"}
                      value={destination.bucket ?? ""}
                      onChange={(event) => setDestination({ bucket: event.target.value || undefined })}
                    />
                  </label>
                  <label className="space-y-1.5 text-sm font-medium text-slate-700">
                    <span>{isCOS ? "SecretId" : "AccessKey ID"}</span>
                    <Input
                      type="password"
                      autoComplete="new-password"
                      required={draft.enabled && !accessKeyConfigured}
                      placeholder={accessKeyConfigured ? "已保存，留空沿用" : undefined}
                      value={destination.accessKeyId ?? ""}
                      onChange={(event) => setDestination({ accessKeyId: event.target.value || undefined })}
                    />
                  </label>
                  <label className="space-y-1.5 text-sm font-medium text-slate-700">
                    <span>{isCOS ? "SecretKey" : "AccessKey Secret"}</span>
                    <Input
                      type="password"
                      autoComplete="new-password"
                      required={draft.enabled && !secretConfigured}
                      placeholder={secretConfigured ? "已保存，留空沿用" : undefined}
                      value={destination.secretAccessKey ?? ""}
                      onChange={(event) => setDestination({ secretAccessKey: event.target.value || undefined })}
                    />
                  </label>
                  <label className="space-y-1.5 text-sm font-medium text-slate-700 sm:col-span-2">
                    <span>对象前缀（可选）</span>
                    <Input
                      placeholder="例如 bugodoc/backup"
                      value={destination.prefix ?? ""}
                      onChange={(event) => setDestination({ prefix: event.target.value || undefined })}
                    />
                  </label>
                </>
              )}
            </div>
          </fieldset>

          <Button type="submit" className="gap-2" disabled={!dirty || pending !== null}>
            {pending === "save" ? <LoaderCircle size={15} className="animate-spin" /> : <Save size={15} />}
            {pending === "save" ? "保存中" : "保存配置"}
          </Button>
        </form>

        <section aria-labelledby="backup-status-heading" className="min-w-0 space-y-4 rounded-lg border border-slate-200 p-4 sm:p-5">
          {settings.nextRunAt && (
            <div className="space-y-0.5 border-b border-slate-200 pb-4">
              <h3 className="text-xs font-medium text-slate-500">下次自动备份 · {settings.timeZone}</h3>
              <p className="text-sm text-slate-700">{formatBackupTime(settings.nextRunAt, settings.timeZone)}</p>
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 id="backup-status-heading" className="text-sm font-semibold text-slate-900">最近一次备份</h3>
            <Badge variant={status?.state === "failed" ? "destructive" : "secondary"}>
              {status ? statusLabels[status.state] : "暂无记录"}
            </Badge>
          </div>
          {status && (
            <dl aria-live="polite" className="space-y-2 text-sm">
              <div className="space-y-0.5">
                <dt className="text-xs text-slate-500">开始时间 · {settings.timeZone}</dt>
                <dd className="text-slate-700">{formatBackupTime(status.startedAt, settings.timeZone)}</dd>
              </div>
              {status.finishedAt && (
                <div className="space-y-0.5">
                  <dt className="text-xs text-slate-500">结束时间</dt>
                  <dd className="text-slate-700">{formatBackupTime(status.finishedAt, settings.timeZone)}</dd>
                </div>
              )}
              {status.objectName && (
                <div className="space-y-0.5">
                  <dt className="text-xs text-slate-500">备份文件</dt>
                  <dd className="break-all text-slate-700">{status.objectName}</dd>
                </div>
              )}
              {status.message && (
                <div className="space-y-0.5">
                  <dt className="text-xs text-slate-500">执行信息</dt>
                  <dd className="break-words text-slate-700">{status.message}</dd>
                </div>
              )}
            </dl>
          )}
          {statusUnavailable && <p role="status" className="text-xs text-amber-700">暂时无法刷新备份状态。</p>}
          <div className="space-y-2 border-t border-slate-200 pt-4">
            <Button
              type="button"
              variant="outline"
              className="gap-2"
              disabled={!destinationReady || dirty || pending !== null || running}
              onClick={() => void runBackup()}
            >
              {running || pending === "run" ? <LoaderCircle size={15} className="animate-spin" /> : <CloudUpload size={15} />}
              {running || pending === "run" ? "备份中" : "立即备份"}
            </Button>
            {(dirty || !destinationReady) && (
              <p className="text-xs text-slate-500">{dirty ? "请先保存配置。" : "请先设置并保存备份渠道和密钥。"}</p>
            )}
          </div>
        </section>
      </div>
    </AdminPageCard>
  );
}
