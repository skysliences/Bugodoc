import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AdminProfile, DataGateway } from "../../data-access";
import { AdminProfilePage } from "./AdminProfilePage";

const { showToastMock } = vi.hoisted(() => ({
  showToastMock: vi.fn()
}));

vi.mock("../../components/ui/toast", () => {
  return {
    showToast: showToastMock
  };
});

describe("AdminProfilePage", () => {
  beforeEach(() => {
    showToastMock.mockReset();
  });

  it("allows a logged-in normal user to update personal profile information", async () => {
    const profile: AdminProfile = {
      userId: "user-1",
      email: "user@example.com",
      name: "普通用户",
      avatarUrl: "",
      roles: [],
      createdAt: "2026-04-05T00:00:00Z",
      updatedAt: "2026-04-05T00:00:00Z"
    };
    const updatedProfile: AdminProfile = {
      ...profile,
      name: "普通用户已更新"
    };

    const getProfile = vi.fn().mockResolvedValue(profile);
    const updateProfile = vi.fn().mockResolvedValue(updatedProfile);
    const updatePassword = vi.fn().mockResolvedValue(undefined);
    const uploadAvatar = vi.fn().mockResolvedValue(updatedProfile);
    const onProfileUpdated = vi.fn();

    const dataGateway = {
      auth: { listPasskeys: vi.fn().mockResolvedValue({ enabled: false, passkeys: [] }) },
      admin: {
        getProfile,
        updateProfile,
        updatePassword,
        uploadAvatar,
        listApiKeys: vi.fn().mockResolvedValue({ items: [] })
      }
    } as unknown as DataGateway;

    const user = userEvent.setup();
    render(<AdminProfilePage dataGateway={dataGateway} onProfileUpdated={onProfileUpdated} />);

    const nameInput = (await screen.findByPlaceholderText("输入昵称")) as HTMLInputElement;
    await user.clear(nameInput);
    await user.type(nameInput, "  普通用户已更新  ");
    await user.click(screen.getByRole("button", { name: "保存个人信息" }));

    await waitFor(() => {
      expect(updateProfile).toHaveBeenCalledWith({ name: "普通用户已更新" });
    });
    expect(onProfileUpdated).toHaveBeenCalledWith(updatedProfile);
    expect(showToastMock).toHaveBeenCalledWith("个人信息已更新", "success");
  });

  it("allows a logged-in normal user to update password", async () => {
    const profile: AdminProfile = {
      userId: "user-2",
      email: "user2@example.com",
      name: "普通用户二号",
      avatarUrl: "",
      roles: [],
      createdAt: "2026-04-05T00:00:00Z",
      updatedAt: "2026-04-05T00:00:00Z"
    };

    const getProfile = vi.fn().mockResolvedValue(profile);
    const updateProfile = vi.fn().mockResolvedValue(profile);
    const updatePassword = vi.fn().mockResolvedValue(undefined);
    const uploadAvatar = vi.fn().mockResolvedValue(profile);

    const dataGateway = {
      auth: { listPasskeys: vi.fn().mockResolvedValue({ enabled: false, passkeys: [] }) },
      admin: {
        getProfile,
        updateProfile,
        updatePassword,
        uploadAvatar,
        listApiKeys: vi.fn().mockResolvedValue({ items: [] })
      }
    } as unknown as DataGateway;

    const user = userEvent.setup();
    render(<AdminProfilePage dataGateway={dataGateway} />);

    await screen.findByDisplayValue("普通用户二号");

    await user.type(screen.getByPlaceholderText("输入当前密码"), "123456");
    await user.type(screen.getByPlaceholderText("至少 6 位"), "newpass123");
    await user.type(screen.getByPlaceholderText("再次输入新密码"), "newpass123");
    await user.click(screen.getByRole("button", { name: "更新密码" }));

    await waitFor(() => {
      expect(updatePassword).toHaveBeenCalledWith({
        currentPassword: "123456",
        newPassword: "newpass123",
        confirmPassword: "newpass123"
      });
    });
    expect(showToastMock).toHaveBeenCalledWith("密码修改成功", "success");
  });

  it("allows a normal user to create, copy, and revoke a scoped API key", async () => {
    const profile: AdminProfile = {
      userId: "user-3",
      email: "user3@example.com",
      name: "普通用户",
      avatarUrl: "",
      roles: [],
      createdAt: "2026-04-05T00:00:00Z",
      updatedAt: "2026-04-05T00:00:00Z"
    };
    const createApiKey = vi.fn().mockResolvedValue({
      key: {
        id: "key-1",
        name: "同步脚本",
        scopes: ["documents:read"],
        createdAt: "2026-04-05T00:00:00Z",
        lastUsedAt: null
      },
      token: "test-api-key"
    });
    const revokeApiKey = vi.fn().mockResolvedValue(undefined);
    const dataGateway = {
      auth: { listPasskeys: vi.fn().mockResolvedValue({ enabled: false, passkeys: [] }) },
      admin: {
        getProfile: vi.fn().mockResolvedValue(profile),
        listApiKeys: vi.fn().mockResolvedValue({ items: [] }),
        createApiKey,
        revokeApiKey
      }
    } as unknown as DataGateway;
    const user = userEvent.setup();
    render(<AdminProfilePage dataGateway={dataGateway} />);

    await user.type(await screen.findByRole("textbox", { name: "密钥名称" }), " 同步脚本 ");
    const createButton = screen.getByRole("button", { name: "创建 API 密钥" });
    expect(createButton).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: "读取和搜索" }));
    await user.click(createButton);
    expect(await screen.findByRole("textbox", { name: "新 API 密钥" })).toHaveValue("test-api-key");
    expect(createApiKey).toHaveBeenCalledWith({ name: "同步脚本", scopes: ["documents:read"] });

    await user.click(screen.getByRole("button", { name: "复制密钥" }));
    expect(await navigator.clipboard.readText()).toBe("test-api-key");
    await user.click(screen.getByRole("button", { name: "完成" }));
    expect(screen.queryByRole("textbox", { name: "新 API 密钥" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "撤销 API 密钥 同步脚本" }));
    expect(revokeApiKey).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "确认撤销" }));
    await screen.findByText("尚未创建 API 密钥。");
    expect(revokeApiKey).toHaveBeenCalledWith("key-1");
  });
});
