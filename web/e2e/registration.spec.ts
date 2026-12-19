import { expect, test, type Locator, type Page } from "@playwright/test";

async function loginAs(page: Page, username: string, password: string): Promise<void> {
  await page.goto("/login");
  await page.getByLabel("Tên đăng nhập").fill(username);
  await page.getByLabel("Mật khẩu").fill(password);
  await page.getByRole("button", { name: "Đăng nhập" }).click();
  await page.waitForURL("**/registration");
  await expect(page.getByText(/Sinh viên:/)).toBeVisible();
}

function sectionPicker(page: Page): Locator {
  return page.locator("section", { hasText: "Chọn lớp và nhóm thực hành" });
}

function enrollmentSection(page: Page): Locator {
  return page.locator("section", { hasText: "Học phần đã đăng ký" });
}

function optionSubmitButton(page: Page, optionText: string): Locator {
  return sectionPicker(page)
    .locator("div.rounded-lg.border")
    .filter({ hasText: optionText })
    .locator('button[data-testid^="submit-option-"]')
    .first();
}

function activeEnrollmentRows(page: Page): Locator {
  return enrollmentSection(page)
    .locator("div.rounded-lg.border")
    .filter({ hasText: "Đang giữ chỗ" });
}

async function waitForEnrollmentsLoaded(page: Page): Promise<void> {
  const loadedMarker = enrollmentSection(page)
    .getByText(/Chưa có đăng ký nào trong học kỳ này\.|Đang giữ chỗ|Đã hủy|Đã chốt/)
    .first();
  await expect(loadedMarker).toBeVisible();
}

async function cancelAllActiveEnrollments(page: Page): Promise<void> {
  await waitForEnrollmentsLoaded(page);
  while (true) {
    const activeRow = activeEnrollmentRows(page).first();
    if ((await activeRow.count()) === 0) {
      break;
    }
    const cancelBtn = activeRow.getByRole("button", { name: "Hủy đăng ký" });
    await cancelBtn.click();
    await page.getByRole("button", { name: "Xác nhận" }).click();
    await expect(activeRow).toHaveCount(0).catch(() => {});
    await page.waitForTimeout(150);
  }
}

test.describe("Milestone 1 Student Registration E2E", () => {
  test("login, reload (F5), and logout preserve DB state and revoke session", async ({ page, context }) => {
    // Unauthenticated navigation to /registration redirects to /login
    await page.goto("/registration");
    await page.waitForURL("**/login");

    await loginAs(page, "sv01", "Student@12345");
    await expect(page.getByText("Sinh viên: Nguyễn Minh An (SV001)")).toBeVisible();
    await expect(page.getByRole("button", { name: /CS101/ })).toBeVisible();

    // Verify HttpOnly session cookie exists and no tokens appear in Web Storage
    const cookies = await context.cookies();
    const sessionCookie = cookies.find((c) => c.name === "cr_session" || c.name === "__Host-session");
    expect(sessionCookie).toBeDefined();
    expect(sessionCookie?.httpOnly).toBe(true);

    const storageDump = await page.evaluate(() => ({
      local: { ...window.localStorage },
      session: { ...window.sessionStorage },
    }));
    expect(JSON.stringify(storageDump)).not.toContain("access_token");
    expect(Object.keys(storageDump.session)).toHaveLength(0);

    // Reload (F5) preserves session
    await page.reload();
    await expect(page).toHaveURL(/\/registration/);
    await expect(page.getByText("Sinh viên: Nguyễn Minh An (SV001)")).toBeVisible();

    // Logout revokes backend session and clears cookie
    await page.getByRole("button", { name: "Đăng xuất" }).click();
    await page.waitForURL("**/login");
    await page.goto("/registration");
    await page.waitForURL("**/login");
  });

  test("two concurrent student browsers race for last seat of CS101 TH1", async ({ browser }) => {
    const ctx1 = await browser.newContext();
    const ctx2 = await browser.newContext();
    const page1 = await ctx1.newPage();
    const page2 = await ctx2.newPage();

    try {
      await loginAs(page1, "sv01", "Student@12345");
      await loginAs(page2, "sv02", "Student@12345");
      await cancelAllActiveEnrollments(page1);
      await cancelAllActiveEnrollments(page2);

      await page1.getByRole("button", { name: /CS101/ }).click();
      await page2.getByRole("button", { name: /CS101/ }).click();

      const btn1 = optionSubmitButton(page1, "Nhóm TH TH1");
      const btn2 = optionSubmitButton(page2, "Nhóm TH TH1");
      await expect(btn1).toBeEnabled();
      await expect(btn2).toBeEnabled();

      // Concurrent click on the last seat of TH1 (capacity=1)
      await Promise.all([btn1.click(), btn2.click()]);

      await Promise.all([
        expect(page1.locator('[role="status"], [role="alert"]').filter({ hasText: /Đăng ký thành công|Yêu cầu bị từ chối/ }).first()).toBeVisible(),
        expect(page2.locator('[role="status"], [role="alert"]').filter({ hasText: /Đăng ký thành công|Yêu cầu bị từ chối/ }).first()).toBeVisible(),
      ]);

      const text1 = (await page1.locator("main").innerText()) || "";
      const text2 = (await page2.locator("main").innerText()) || "";
      const winCount =
        (text1.includes("Đăng ký thành công") ? 1 : 0) +
        (text2.includes("Đăng ký thành công") ? 1 : 0);
      const fullLabCount =
        (text1.includes("Nhóm thực hành đã đầy.") ? 1 : 0) +
        (text2.includes("Nhóm thực hành đã đầy.") ? 1 : 0);

      expect(winCount).toBe(1);
      expect(fullLabCount).toBe(1);

      // Reload both browsers and verify DB truth has exactly 1 active enrollment across both
      await page1.reload();
      await page2.reload();
      await waitForEnrollmentsLoaded(page1);
      await waitForEnrollmentsLoaded(page2);
      const held1 = await activeEnrollmentRows(page1).count();
      const held2 = await activeEnrollmentRows(page2).count();
      expect(held1 + held2).toBe(1);
    } finally {
      await cancelAllActiveEnrollments(page1).catch(() => {});
      await cancelAllActiveEnrollments(page2).catch(() => {});
      await ctx1.close();
      await ctx2.close();
    }
  });

  test("switching from TH2 to full TH1 fails cleanly and keeps TH2 after reload", async ({ browser }) => {
    const ctx1 = await browser.newContext();
    const ctx2 = await browser.newContext();
    const holderPage = await ctx1.newPage();
    const switcherPage = await ctx2.newPage();

    try {
      await loginAs(holderPage, "sv01", "Student@12345");
      await loginAs(switcherPage, "sv02", "Student@12345");
      await cancelAllActiveEnrollments(holderPage);
      await cancelAllActiveEnrollments(switcherPage);

      // sv01 fills TH1 (capacity 1)
      await holderPage.getByRole("button", { name: /CS101/ }).click();
      await optionSubmitButton(holderPage, "Nhóm TH TH1").click();
      await expect(holderPage.getByText(/Đăng ký thành công/)).toBeVisible();

      // sv02 registers TH2 cleanly
      await switcherPage.getByRole("button", { name: /CS101/ }).click();
      await optionSubmitButton(switcherPage, "Nhóm TH TH2").click();
      await expect(switcherPage.getByText(/Đăng ký thành công/)).toBeVisible();

      // sv02 tries switching from TH2 to full TH1
      await optionSubmitButton(switcherPage, "Nhóm TH TH1").click();
      await expect(switcherPage.getByText(/Nhóm thực hành đã đầy\./)).toBeVisible();

      // Reload confirms sv02 still holds TH2 cleanly
      await switcherPage.reload();
      await expect(activeEnrollmentRows(switcherPage).filter({ hasText: /Nhóm TH TH2/ })).toBeVisible();
    } finally {
      await cancelAllActiveEnrollments(holderPage).catch(() => {});
      await cancelAllActiveEnrollments(switcherPage).catch(() => {});
      await ctx1.close();
      await ctx2.close();
    }
  });

  test("cancel active enrollment updates seats and survives reload", async ({ page }) => {
    await loginAs(page, "sv01", "Student@12345");
    await cancelAllActiveEnrollments(page);

    await page.getByRole("button", { name: /MATH101/ }).click();
    await optionSubmitButton(page, "Lớp chính L01").click();
    await expect(page.getByText(/Đăng ký thành công/)).toBeVisible();

    const activeMathRow = activeEnrollmentRows(page).filter({ hasText: "MATH101" }).first();
    await expect(activeMathRow).toBeVisible();
    await expect(enrollmentSection(page).getByText("Tổng tín chỉ đang giữ: 3 / 21")).toBeVisible();

    await activeMathRow.getByRole("button", { name: "Hủy đăng ký" }).click();
    await page.getByRole("button", { name: "Xác nhận" }).click();
    await expect(enrollmentSection(page).getByText("Tổng tín chỉ đang giữ: 0 / 21")).toBeVisible();
    await expect(activeEnrollmentRows(page)).toHaveCount(0);

    await page.reload();
    await expect(enrollmentSection(page).getByText("Tổng tín chỉ đang giữ: 0 / 21")).toBeVisible();
    await expect(activeEnrollmentRows(page)).toHaveCount(0);
  });

  test("network timeout/abort during registration locks UI without retry and resyncs DB state", async ({ page }) => {
    await loginAs(page, "sv01", "Student@12345");
    await cancelAllActiveEnrollments(page);

    let postCount = 0;
    await page.route("**/api/v1/registrations", async (route) => {
      if (route.request().method() === "POST") {
        postCount += 1;
        // Let backend actually commit in PostgreSQL, then simulate dropped/timed-out browser response
        await route.fetch();
        await route.abort("timedout");
        return;
      }
      await route.continue();
    });

    await page.getByRole("button", { name: /MATH101/ }).click();
    const submitBtn = optionSubmitButton(page, "Lớp chính L02");
    await submitBtn.click();

    await expect(page.getByText("Đã cập nhật danh sách đăng ký")).toBeVisible();
    expect(postCount).toBe(1);
    await expect(activeEnrollmentRows(page).filter({ hasText: "MATH101" }).first()).toBeVisible();

    await page.unroute("**/api/v1/registrations");
    await cancelAllActiveEnrollments(page);
  });

  test("window opening while waiting on page unlocks register button without F5", async ({ page }) => {
    await loginAs(page, "sv01", "Student@12345");
    await cancelAllActiveEnrollments(page);

    let semestersIntercepted = false;
    await page.route("**/api/v1/semesters", async (route) => {
      if (!semestersIntercepted) {
        semestersIntercepted = true;
        const upstream = await route.fetch();
        const json = (await upstream.json()) as {
          items: Array<{
            active_period: unknown;
            periods: Array<{ opens_at: string; closes_at: string }>;
          }>;
        };
        const openSoon = new Date(Date.now() + 600).toISOString();
        const closeLater = new Date(Date.now() + 3_600_000).toISOString();
        if (json.items.length > 0 && json.items[0].periods.length > 0) {
          json.items[0].active_period = null;
          json.items[0].periods[0].opens_at = openSoon;
          json.items[0].periods[0].closes_at = closeLater;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(json),
        });
        return;
      }
      await route.continue();
    });

    await page.reload();
    await page.getByRole("button", { name: /MATH101/ }).click();
    const submitBtn = optionSubmitButton(page, "Lớp chính L02");
    await expect(submitBtn).toBeDisabled();

    // Without reload, boundary timer invalidates semesters and enables button
    await expect(submitBtn).toBeEnabled({ timeout: 5_000 });
    await page.unroute("**/api/v1/semesters");
    await submitBtn.click();
    await expect(page.getByText(/Đăng ký thành công/)).toBeVisible();
    await cancelAllActiveEnrollments(page);
  });

  test("recovery waits until request_id result is confirmed before showing synced", async ({ page }) => {
    await loginAs(page, "sv01", "Student@12345");
    await cancelAllActiveEnrollments(page);

    let postCount = 0;
    let statusCalls = 0;
    await page.route("**/api/v1/registrations", async (route) => {
      if (route.request().method() === "POST") {
        postCount += 1;
        await route.fetch();
        await route.abort("timedout");
        return;
      }
      await route.continue();
    });
    await page.route("**/api/v1/registrations/requests/*", async (route) => {
      statusCalls += 1;
      if (statusCalls === 1) {
        const reqId = route.request().url().split("/").pop() ?? "";
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ request_id: reqId, found: false }),
        });
        return;
      }
      await route.continue();
    });

    await page.getByRole("button", { name: /MATH101/ }).click();
    await expect(sectionPicker(page).getByTestId("selected-offering-heading")).toContainText("MATH101");
    await optionSubmitButton(page, "Lớp chính L02").click();

    await expect(page.getByText("Đã cập nhật danh sách đăng ký")).toBeVisible();
    expect(postCount).toBe(1);
    expect(statusCalls).toBeGreaterThanOrEqual(2);
    await expect(page.getByText(/Đăng ký thành công/)).toBeVisible();
    await expect(activeEnrollmentRows(page).filter({ hasText: "MATH101" }).first()).toBeVisible();

    await page.unroute("**/api/v1/registrations/requests/*");
    await page.unroute("**/api/v1/registrations");
    await cancelAllActiveEnrollments(page);
  });

  test("manual recheck stays unconfirmed while found=false and stop-waiting opens AlertDialog to unresolved then confirms later", async ({ page }) => {
    await loginAs(page, "sv01", "Student@12345");
    await cancelAllActiveEnrollments(page);

    let postCount = 0;
    let forceNotFound = true;
    await page.route("**/api/v1/registrations", async (route) => {
      if (route.request().method() === "POST") {
        postCount += 1;
        await route.fetch();
        await route.abort("timedout");
        return;
      }
      await route.continue();
    });
    await page.route("**/api/v1/registrations/requests/*", async (route) => {
      if (forceNotFound) {
        const reqId = route.request().url().split("/").pop() ?? "";
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ request_id: reqId, found: false }),
        });
        return;
      }
      await route.continue();
    });

    await page.getByRole("button", { name: /MATH101/ }).click();
    await optionSubmitButton(page, "Lớp chính L02").click();

    await expect(page.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByRole("button", { name: "Kiểm tra lại kết quả" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Dừng chờ xác nhận" })).toBeVisible();

    // Manual recheck with found=false does NOT falsely report updated/synced
    await page.getByRole("button", { name: "Kiểm tra lại kết quả" }).click();
    await expect(page.getByText("Mất phản hồi từ máy chủ — đang xác minh kết quả yêu cầu")).toBeVisible();
    await expect(page.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByText("Đã cập nhật danh sách đăng ký")).not.toBeVisible();

    // Stop waiting requires AlertDialog confirmation and transitions to unresolved without cancelling transaction
    await page.getByRole("button", { name: "Dừng chờ xác nhận" }).click();
    await expect(
      page.getByText(
        "Hệ thống chưa xác định được kết quả của yêu cầu trước. Yêu cầu này vẫn có thể được xử lý. Bạn có muốn dừng chờ và tiếp tục sử dụng hệ thống không?",
      ),
    ).toBeVisible();
    await page.getByRole("button", { name: "Xác nhận" }).click();
    await expect(page.getByText("Đang có yêu cầu trước chưa xác định kết quả")).toBeVisible();

    // Once backend status lookup succeeds, clicking recheck resolves unresolved -> synced with preserved request_id
    forceNotFound = false;
    await page.getByRole("button", { name: "Kiểm tra lại kết quả" }).click();
    await expect(page.getByText("Đã cập nhật danh sách đăng ký")).toBeVisible();
    await expect(page.getByText(/Đăng ký thành công/)).toBeVisible();
    expect(postCount).toBe(1);

    await page.unroute("**/api/v1/registrations/requests/*");
    await page.unroute("**/api/v1/registrations");
    await cancelAllActiveEnrollments(page);
  });
});
