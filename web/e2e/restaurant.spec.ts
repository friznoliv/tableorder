import { expect, Page, test } from "@playwright/test";
import { randomUUID } from "node:crypto";

const password = "TableOrder!25";

async function staff(page: Page, path: string, user: string) {
  await page.goto(path);
  await page.getByLabel("Email").fill(user);
  await page.getByLabel("Пароль").fill(password);
  await page.getByRole("button", { name: "Войти", exact: true }).click();
}

test("гость бронирует и оплачивает, кухня готовит, администратор закрывает", async ({ page, browser, baseURL }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Меню ресторана" })).toBeVisible();

  await page.getByRole("button", { name: "Войти", exact: true }).click();
  await page.getByRole("button", { name: "Создать аккаунт", exact: true }).click();
  await page.getByLabel("Имя", { exact: true }).fill("Гость TableOrder");
  await page.getByLabel("Email").fill(randomUUID() + "@tableorder.test");
  await page.getByLabel("Пароль").fill(password);
  await page.getByRole("button", { name: "Зарегистрироваться" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await page.getByRole("button", { name: "Забронировать столик", exact: true }).click();
  const tomorrow = new Date(Date.now() + 86400_000);
  await page.getByLabel("Дата", { exact: true }).fill(
    new Intl.DateTimeFormat("sv-SE", { timeZone: "Asia/Yekaterinburg" }).format(tomorrow),
  );
  await page.getByRole("button", { name: "12:00", exact: true }).click();
  await page.locator(".table-option").first().click();
  await page.getByRole("button", { name: "Подтвердить бронь" }).click();
  await expect(page.getByText("Столик забронирован", { exact: true })).toBeVisible();

  await page.getByRole("link", { name: "Меню", exact: true }).click();
  await page.getByRole("button", { name: "Горячее", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Буррата с томатами" })).toHaveCount(0);
  await page.getByRole("button", { name: "Добавить Тальятелле с грибами" }).click();
  await page.getByRole("button", { name: /Корзина/ }).click();
  await page.getByLabel("Получение").selectOption("dine_in");
  await page.getByLabel("Бронь", { exact: true }).selectOption({ index: 1 });
  await page.getByRole("button", { name: "Оформить заказ" }).click();
  const order = page.getByRole("article").filter({ hasText: "К столику" }).first();
  const heading = await order.getByRole("heading").innerText();
  await order.getByRole("button", { name: "Перейти к оплате" }).click();
  await page.getByRole("button", { name: "Подтвердить тестовый платёж" }).click();
  await expect(order.locator(".status")).toHaveText("Принят");

  const kitchenContext = await browser.newContext({ baseURL });
  const adminContext = await browser.newContext({ baseURL });
  try {
    const kitchen = await kitchenContext.newPage();
    await staff(kitchen, "/kitchen", "cook@tableorder.test");
    const ticket = kitchen.getByRole("article").filter({ hasText: heading });
    await ticket.getByRole("button", { name: "Начать готовить" }).click();
    await expect(order.locator(".status")).toHaveText("Готовится");
    await ticket.getByRole("button", { name: "Готово: Тальятелле с грибами" }).click();
    await expect(order.locator(".status")).toHaveText("Готов");

    const admin = await adminContext.newPage();
    await staff(admin, "/admin", "admin@tableorder.test");
    await admin.getByRole("button", { name: "Заказы", exact: true }).click();
    const adminOrder = admin.getByRole("article").filter({ hasText: heading });
    await adminOrder.getByRole("button", { name: "Выдать заказ" }).click();
    await adminOrder.getByRole("button", { name: "Закрыть заказ" }).click();
    await expect(order.locator(".status")).toHaveText("Завершён");
  } finally {
    await kitchenContext.close();
    await adminContext.close();
  }
});

test("мобильное меню не выходит за ширину экрана", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Меню ресторана" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await page.getByRole("button", { name: "Разделы" }).click();
  await page.getByRole("link", { name: "Бронирование", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Забронировать столик" })).toBeVisible();
});
