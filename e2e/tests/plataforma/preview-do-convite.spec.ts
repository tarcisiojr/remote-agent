import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { containerOf } from "../../support/access.ts";
import { docker } from "../../support/docker.ts";
import { makeTeam, setSharing, shareWith } from "../../support/sharing.ts";
import { expect, test } from "../../support/test.ts";
import { expectConnected, openSession, signIn } from "../../support/ui.ts";

const APP = readFileSync(
  join(import.meta.dirname, "../../platform/aplicacao.py"),
  "utf8",
);

// Muda as regras da organização, e o fim as devolve ao padrão.
test.afterEach(({ admin }) => setSharing(admin, {}));

test("a dona abre a aplicação de uma porta a uma colega, e corta na hora", async ({
  admin,
  page,
  browser,
  newPerson,
}) => {
  test.setTimeout(180_000);
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")];
  await makeTeam(admin, [ana, duda]);
  const title = `Loja ${randomUUID().slice(0, 6)}`;
  const { id } = await ana.createSandbox({ title });
  const container = await containerOf(id);
  const startApp = () => docker("exec", "-d", container, "python3", "-c", APP);
  await startApp();
  await signIn(page, ana);
  await expectConnected(page, title);
  await openSession(page, title, "loja");
  const { guest, shareId } = await shareWith(
    browser,
    ana,
    duda,
    id,
    "loja",
    "watch",
  );
  const access = `/api/v1/sandboxes/${id}/sessions/loja/shares/access`;
  const allow = async (previewPort: number) =>
    (await ana.api.fetch("PUT", access, { shareId, previewPort })).status();
  const openApp = guest.getByRole("button", { name: "Abrir a aplicação" });
  const enter = async () => {
    const [tab] = await Promise.all([
      guest.waitForEvent("popup"),
      openApp.click(),
    ]);
    await expect(tab.getByRole("heading", { name: "Carrinho" })).toBeVisible();
    await expect(tab.getByText("canal aberto")).toBeVisible();
    return tab;
  };

  await test.step("de fábrica ninguém oferece, e o convite nasce sem ela", async () => {
    expect(await allow(3000)).toBe(403);
    await setSharing(admin, { preview: true });
    expect(
      (
        await duda.api.fetch(
          "POST",
          `/api/v1/shared-sessions/${shareId}/preview`,
        )
      ).status(),
    ).toBe(403);
    await expect(openApp).toHaveCount(0);
  });

  await page.reload(); // o convite foi feito por fora desta tela
  await page.getByRole("button", { name: /^Compartilhar/ }).click();
  await page
    .getByRole("button", { name: "Mudanças e preview para Duda: não vê" })
    .click();
  await expect(
    page.getByText(/com tudo o que a sandbox alcança/),
  ).toBeVisible();
  const port = page.getByRole("combobox", { name: "Preview para Duda" });
  const choose = async (option: string) => {
    await port.click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };
  await choose("Porta 3000");
  await expect(openApp).toBeVisible({ timeout: 10_000 });
  const tab = await enter();
  const address = new URL(tab.url());

  await test.step("a aplicação não sabe quem é a colega, e o cookie dela não sai do endereço", async () => {
    expect(address.hostname).toBe(`${shareId}-3000.preview.localhost`);
    const seen = await tab.evaluate(() =>
      fetch("/visto").then((r) => r.text()),
    );
    for (const secret of [shareId, id, duda.email, "ra_session", "ra_preview"])
      expect(seen).not.toContain(secret);
    const cookies = await guest.context().cookies();
    expect(cookies.find((c) => c.name === "carrinho")?.domain).toBe(
      address.hostname,
    );
  });

  await test.step("um formulário com no-referrer funciona", async () => {
    await tab.getByRole("button", { name: "Comprar" }).click();
    await expect(
      tab.getByRole("heading", { name: "Compra feita" }),
    ).toBeVisible();
    await tab.goto(address.href);
  });

  await test.step("a página do convite não age no preview da própria colega", async () => {
    const own = await duda.createSandbox({
      title: `Dela ${randomUUID().slice(0, 6)}`,
    });
    await docker("exec", "-d", await containerOf(own.id), "python3", "-c", APP);
    const dudas = await guest.context().newPage();
    await expect(async () => {
      const { url } = await duda.api.send<{ url: string }>(
        "POST",
        `/api/v1/sandboxes/${own.id}/previews`,
        { port: 3000 },
      );
      await dudas.goto(url);
      await expect(dudas.getByText("canal aberto")).toBeVisible({
        timeout: 2_000,
      });
    }).toPass();
    // O mesmo endereço abre um canal na página dela, e não na do convite.
    const channel = (from: typeof tab) =>
      from.evaluate(
        (url) =>
          new Promise<string>((resolve) => {
            const ws = new WebSocket(url);
            ws.onopen = () => resolve("abriu");
            ws.onerror = () => resolve("recusado");
          }),
        `ws://${new URL(dudas.url()).host}/canal`,
      );
    expect(await channel(dudas)).toBe("abriu");
    expect(await channel(tab)).toBe("recusado");
    await dudas.close();
  });

  await test.step("o endereço repassado não abre, nem para a dona", async () => {
    const other = await page.context().newPage();
    await other.goto(address.href);
    await expect(other.getByText(/não está aberta para você/)).toBeVisible();
    await other.close();
    const stranger = await (await browser.newContext()).newPage();
    await stranger.goto(address.href);
    await expect(stranger.getByLabel("E-mail")).toBeVisible();
    await stranger.context().close();
  });

  await test.step("com a aplicação parada, a tela diz", async () => {
    await docker(
      "exec",
      container,
      "sh",
      "-c",
      "kill $(cat /tmp/aplicacao.pid)",
    );
    await expect(guest.getByText("A aplicação não está no ar")).toBeVisible({
      timeout: 15_000,
    });
    await tab.reload();
    await expect(tab.getByText(/A aplicação não está no ar/)).toBeVisible();
    await startApp();
    await expect(openApp).toBeVisible({ timeout: 15_000 });
    await tab.close();
  });

  await test.step("a dona fecha, e o que estava aberto cai", async () => {
    const using = await enter();
    await choose("Desligado");
    await expect(using.getByText("canal cortado")).toBeVisible({
      timeout: 5_000,
    });
    await using.reload();
    await expect(
      using.getByText(/não pode mais abrir esta aplicação/),
    ).toBeVisible();
    await expect(
      guest.getByText("Ana fechou a aplicação para você"),
    ).toBeVisible({ timeout: 10_000 });
    await using.close();
  });

  await test.step("a organização desliga a regra: cai também, e religar não devolve", async () => {
    expect(await allow(3000)).toBe(204);
    await expect(openApp).toBeVisible({ timeout: 10_000 });
    const using = await enter();
    await setSharing(admin, {});
    await expect(using.getByText("canal cortado")).toBeVisible({
      timeout: 5_000,
    });
    await setSharing(admin, { preview: true });
    await using.reload();
    await expect(
      using.getByText(/não pode mais abrir esta aplicação/),
    ).toBeVisible();
  });

  await test.step("a auditoria diz quem abriu e quando, e não o que viu", async () => {
    type Event = { action: string; target: string; detail: string };
    const { results } = await admin.send<{ results: Event[] }>(
      "GET",
      "/api/v1/audit?_limit=200",
    );
    const mine = results.filter((e) => e.target === id);
    expect(
      mine.filter((e) => e.action === "session.preview_open").length,
    ).toBeGreaterThanOrEqual(3);
    expect(mine.map((e) => e.action)).toEqual(
      expect.arrayContaining(["session.access_on", "session.access_off"]),
    );
    expect(JSON.stringify(mine)).not.toContain("/visto");
  });
  await guest.context().close();
});
