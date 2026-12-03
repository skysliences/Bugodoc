import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { AdminBackupSettings, DataGateway } from "../../data-access";
import { AdminBackupPage } from "./AdminBackupPage";

afterEach(() => vi.unstubAllGlobals());

it("keeps saved credentials masked and sends only the credentials of the selected backup channel", async () => {
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    unobserve() {}
  });
  const savedOSS: AdminBackupSettings = {
    enabled: false,
    time: "03:00",
    timeZone: "Asia/Shanghai",
    destination: {
      channel: "oss",
      region: "cn-hangzhou",
      bucket: "bugodoc-backups",
      accessKeyConfigured: true,
      secretConfigured: true
    }
  };
  const savedCTFile: AdminBackupSettings = {
    ...savedOSS,
    time: "04:30",
    timeZone: "Asia/Tokyo",
    destination: { channel: "ctfile", accessKeyConfigured: false, secretConfigured: true, folderId: "d123" }
  };
  const admin = {
    getBackupSettings: vi.fn().mockResolvedValue(savedOSS),
    updateBackupSettings: vi.fn().mockResolvedValue(savedCTFile),
    runBackup: vi.fn().mockResolvedValue({
      ...savedCTFile,
      status: { state: "running", startedAt: "2026-12-03T00:00:00Z" }
    })
  };
  render(<AdminBackupPage dataGateway={{ admin } as unknown as DataGateway} />);

  const ossSecret = await screen.findByLabelText("AccessKey Secret");
  expect(ossSecret).toHaveValue("");
  expect(ossSecret).toHaveAttribute("placeholder", "已保存，留空沿用");
  fireEvent.change(ossSecret, { target: { value: "edited-oss-secret" } });
  fireEvent.change(screen.getByLabelText("存储服务"), { target: { value: "ctfile" } });

  expect(screen.queryByLabelText("AccessKey Secret")).not.toBeInTheDocument();
  fireEvent.change(screen.getByLabelText("每日运行时间"), { target: { value: "04:30" } });
  fireEvent.change(screen.getByLabelText("时区"), { target: { value: "Asia/Tokyo" } });
  fireEvent.change(screen.getByLabelText("Session Token"), { target: { value: "ctfile-session" } });
  fireEvent.change(screen.getByLabelText("目录 ID（可选）"), { target: { value: "d123" } });
  expect(screen.getByRole("button", { name: "立即备份" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "保存配置" }));

  await waitFor(() => expect(admin.updateBackupSettings).toHaveBeenCalledWith({
    enabled: false,
    time: "04:30",
    timeZone: "Asia/Tokyo",
    destination: { channel: "ctfile", sessionToken: "ctfile-session", folderId: "d123" }
  }));
  expect(screen.getByLabelText("Session Token")).toHaveValue("");
  expect(screen.getByLabelText("Session Token")).toHaveAttribute("placeholder", "已保存，留空沿用");

  fireEvent.click(screen.getByRole("button", { name: "立即备份" }));
  await waitFor(() => expect(admin.runBackup).toHaveBeenCalledOnce());
  expect(await screen.findByRole("button", { name: "备份中" })).toBeDisabled();
});
