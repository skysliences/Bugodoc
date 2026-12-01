import { Copy, KeyRound, LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { showToast } from "../../components/ui/toast";
import type { AdminGateway, ApiKeyScope, ApiKeySummary } from "../../data-access";
import { formatError } from "../../editor/status-utils";
import { useAdminDialogs } from "./AdminDialogs";
import { AdminPageCard } from "./AdminPageLayout";

const scopeOptions: { scope: ApiKeyScope; label: string }[] = [
  { scope: "documents:create", label: "创建文档" },
  { scope: "documents:update", label: "编辑正文" },
  { scope: "documents:read", label: "读取和搜索" },
  { scope: "documents:manage", label: "管理文档和目录" },
  { scope: "documents:files", label: "上传和管理文件" },
  { scope: "documents:export", label: "下载和导出" }
];

function formatDate(value: string) {
  return new Date(value).toLocaleString("zh-CN", { hour12: false });
}

export function AdminApiKeysCard({ admin }: { admin: AdminGateway }) {
  const { confirm, dialogs } = useAdminDialogs();
  const tokenHeadingRef = useRef<HTMLHeadingElement>(null);
  const tokenFieldRef = useRef<HTMLTextAreaElement>(null);
  const [items, setItems] = useState<ApiKeySummary[] | null>(null);
  const [reloadCount, setReloadCount] = useState(0);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [name, setName] = useState("");
  const [scopes, setScopes] = useState<ApiKeyScope[]>([]);
  const [creating, setCreating] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [issuedToken, setIssuedToken] = useState("");
  const busy = creating || revokingId !== null;
  const trimmedName = name.trim();
  const nameTooLong = Array.from(trimmedName).length > 64;

  useEffect(() => {
    let ignore = false;
    async function loadKeys() {
      try {
        const result = await admin.listApiKeys();
        if (!ignore) {
          setItems(result.items);
        }
      } catch (error) {
        if (!ignore) {
          setLoadError(`加载 API 密钥失败：${formatError(error)}`);
        }
      }
    }
    void loadKeys();
    return () => {
      ignore = true;
    };
  }, [admin, reloadCount]);

  useEffect(() => {
    if (issuedToken) {
      tokenHeadingRef.current?.focus();
    }
  }, [issuedToken]);

  async function handleCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || issuedToken || !trimmedName || nameTooLong || scopes.length === 0) {
      return;
    }
    setActionError("");
    setCreating(true);
    try {
      const { key, token } = await admin.createApiKey({ name: trimmedName, scopes });
      setItems((previous) => [key, ...(previous ?? [])]);
      setIssuedToken(token);
      setName("");
      setScopes([]);
    } catch (error) {
      setActionError(`创建 API 密钥失败：${formatError(error)}`);
    } finally {
      setCreating(false);
    }
  }

  async function handleCopy() {
    setActionError("");
    try {
      await navigator.clipboard.writeText(issuedToken);
      showToast("API 密钥已复制", "success");
    } catch {
      tokenFieldRef.current?.focus();
      tokenFieldRef.current?.select();
      setActionError("请手动复制已选中的 API 密钥。");
    }
  }

  async function handleRevoke(key: ApiKeySummary) {
    setRevokingId(key.id);
    setActionError("");
    try {
      const confirmed = await confirm({
        title: `撤销 ${key.name}`,
        description: "此密钥将立即失效，使用它的应用将无法继续调用文档接口。",
        confirmText: "确认撤销",
        tone: "danger"
      });
      if (!confirmed) {
        return;
      }
      await admin.revokeApiKey(key.id);
      setItems((previous) => previous?.filter((item) => item.id !== key.id) ?? []);
      showToast("API 密钥已撤销", "success");
    } catch (error) {
      setActionError(`撤销 API 密钥失败：${formatError(error)}`);
    } finally {
      setRevokingId(null);
    }
  }

  return (
    <AdminPageCard className="rounded-xl border border-slate-200 bg-white shadow-sm" contentClassName="space-y-4 p-5">
      <header className="space-y-1">
        <h3 className="text-lg font-semibold text-slate-900">API 密钥</h3>
        <p className="text-sm text-slate-500">调用文档接口时，系统会检查密钥权限和你当前的空间及文档权限。</p>
      </header>

      {!items && !loadError && <p role="status" className="text-sm text-slate-500">正在加载 API 密钥…</p>}
      {loadError && (
        <div className="flex flex-wrap items-center gap-3">
          <p role="alert" className="text-sm text-rose-700">{loadError}</p>
          <Button type="button" variant="outline" size="sm" onClick={() => {
            setLoadError("");
            setReloadCount((previous) => previous + 1);
          }}>重试</Button>
        </div>
      )}
      {items && (
        <>
          {issuedToken ? (
            <section className="space-y-3 rounded-lg border border-slate-200 bg-slate-50 p-3">
              <h4 ref={tokenHeadingRef} tabIndex={-1} className="text-sm font-semibold text-slate-900">
                API 密钥已创建
              </h4>
              <p className="text-sm text-slate-600">密钥只显示这一次。请复制并妥善保存。</p>
              <Textarea
                ref={tokenFieldRef}
                aria-label="新 API 密钥"
                value={issuedToken}
                readOnly
                rows={2}
                spellCheck={false}
                translate="no"
                className="min-h-0 resize-none break-all bg-white font-mono"
              />
              <div className="flex flex-wrap gap-2">
                <Button type="button" size="sm" onClick={() => void handleCopy()}>
                  <Copy size={14} aria-hidden="true" /> 复制密钥
                </Button>
                <Button type="button" variant="outline" size="sm" onClick={() => {
                  setIssuedToken("");
                  setActionError("");
                }}>完成</Button>
              </div>
            </section>
          ) : (
            <form className="space-y-3" onSubmit={(event) => void handleCreate(event)}>
              <label className="grid w-full max-w-[360px] gap-1.5 text-sm font-medium text-slate-700">
                密钥名称
                <Input
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  placeholder="例如：文档同步"
                  disabled={busy}
                  aria-invalid={nameTooLong}
                  required
                />
              </label>
              {nameTooLong && <p role="alert" className="text-sm text-rose-700">密钥名称最多 64 个字符。</p>}
              <fieldset disabled={busy}>
                <legend className="text-sm font-medium text-slate-700">允许的操作</legend>
                <div className="mt-2 flex flex-wrap gap-x-4 gap-y-2">
                  {scopeOptions.map(({ scope, label }) => (
                    <label key={scope} className="flex items-center gap-2 text-sm text-slate-700">
                      <input
                        type="checkbox"
                        className="size-4 accent-slate-900"
                        checked={scopes.includes(scope)}
                        onChange={(event) => {
                          const checked = event.target.checked;
                          setScopes((previous) => checked
                            ? [...previous, scope]
                            : previous.filter((item) => item !== scope));
                        }}
                      />
                      {label}
                    </label>
                  ))}
                </div>
              </fieldset>
              <Button type="submit" disabled={busy || !trimmedName || nameTooLong || scopes.length === 0}>
                {creating ? <LoaderCircle size={14} className="animate-spin" aria-hidden="true" /> : <KeyRound size={14} aria-hidden="true" />}
                创建 API 密钥
              </Button>
            </form>
          )}

          {items.length > 0 ? (
            <ul aria-label="已创建的 API 密钥" className="divide-y divide-slate-200 rounded-md border border-slate-200">
              {items.map((key) => (
                <li key={key.id} className="flex flex-wrap items-center justify-between gap-3 px-3 py-2.5">
                  <div className="min-w-0 space-y-1">
                    <p className="break-words text-sm font-medium text-slate-900">{key.name}</p>
                    <p className="text-xs text-slate-700">
                      {scopeOptions.filter(({ scope }) => key.scopes.includes(scope)).map(({ label }) => label).join("、")}
                    </p>
                    <p className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-slate-500">
                      <span>创建于 {formatDate(key.createdAt)}</span>
                      <span>{key.lastUsedAt ? `上次使用 ${formatDate(key.lastUsedAt)}` : "尚未使用"}</span>
                    </p>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-label={`撤销 API 密钥 ${key.name}`}
                    disabled={busy || Boolean(issuedToken)}
                    onClick={() => void handleRevoke(key)}
                  >
                    撤销
                  </Button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-slate-500">尚未创建 API 密钥。</p>
          )}
        </>
      )}
      {actionError && <p role="alert" className="text-sm text-rose-700">{actionError}</p>}
      {dialogs}
    </AdminPageCard>
  );
}
