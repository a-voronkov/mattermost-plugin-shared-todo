// Opens the Mattermost web app in Chromium with an existing session, opens the plugin's
// sidebar and checks that it renders the channel's todos. This is what proves a bundle
// works with the server's React (18 on Mattermost 11, 19 on Mattermost 12): the server-side
// checks pass for either bundle on either server.
import {chromium} from 'playwright';

const env = (name) => {
    const value = process.env[name];
    if (!value) {
        throw new Error(`${name} is not set`);
    }
    return value;
};
const url = env('E2E_URL');
const token = env('E2E_TOKEN');
const userId = env('E2E_USER_ID');
const team = env('E2E_TEAM');
const channel = env('E2E_CHANNEL');
const pluginId = env('E2E_PLUGIN_ID');
const artifacts = env('E2E_ARTIFACTS');

const browser = await chromium.launch();
const context = await browser.newContext({viewport: {width: 1440, height: 900}});
await context.addCookies([
    {name: 'MMAUTHTOKEN', value: token, url},
    {name: 'MMUSERID', value: userId, url},
]);
// Skip the "view in the desktop app or the browser?" landing page.
await context.addInitScript(() => {
    window.localStorage.setItem('__landingPageSeen__', 'true');
});
const page = await context.newPage();

// Errors thrown by the plugin's bundle, e.g. a JSX runtime the server does not provide.
const pluginErrors = [];
const consoleLines = [];
page.on('pageerror', (error) => {
    consoleLines.push(`pageerror: ${error.stack || error.message}`);
    if (`${error.stack} ${error.message}`.includes(pluginId) || /ReactJSXRuntime|jsx-runtime/.test(error.message)) {
        pluginErrors.push(error.stack || error.message);
    }
});
page.on('console', (message) => {
    consoleLines.push(`${message.type()}: ${message.text()}`);
    if (message.type() === 'error' && message.text().includes(pluginId)) {
        pluginErrors.push(message.text());
    }
});

let ok = false;
try {
    await page.goto(`${url}/${team}/channels/${channel}`, {waitUntil: 'domcontentloaded'});
    // Should the landing page still appear (its storage key differs between versions), choose
    // the browser.
    const inBrowser = page.getByText('View in Browser');
    if (await inBrowser.waitFor({timeout: 10_000}).then(() => true, () => false)) {
        await inBrowser.click();
    }

    // The app bar icon is registered in the plugin's initialize(): seeing it means the bundle
    // loaded and ran. Clicking it renders the right-hand sidebar, i.e. the plugin's React tree.
    const icon = page.locator(`img[src*="/plugins/${pluginId}/public/app-bar-icon.png"]`).first();
    await icon.waitFor({state: 'attached', timeout: 90_000});
    await icon.evaluate((element) => {
        const target = element.closest('button, a, [role="button"]') || element;
        target.click();
    });

    await page.getByText('E2E parent todo').first().waitFor({timeout: 30_000});
    await page.getByRole('tab', {name: 'Assigned to me'}).first().waitFor({timeout: 10_000});
    // The tree: the parent shows its subtask progress.
    await page.getByText('1/2').first().waitFor({timeout: 10_000});
    // Statuses: every todo has a status chip that opens the status menu. Clicked from the page
    // like the app bar icon: the admin's onboarding overlay covers the screen and would take a
    // pointer click.
    const chip = page.locator('button.shared-todo-status').first();
    await chip.waitFor({timeout: 10_000});
    await chip.evaluate((element) => element.click());
    await page.getByRole('listbox', {name: 'Status'}).first().waitFor({timeout: 10_000});
    await page.keyboard.press('Escape');
    const completedTab = page.getByRole('tab', {name: /Completed/}).first();
    await completedTab.evaluate((element) => element.click());
    await page.getByRole('tab', {name: /Completed/, selected: true}).first().waitFor({timeout: 10_000});
    // Recurring series: exercise the UI on both host React versions. A future start keeps
    // the scheduler from creating the first instance before the explicit "Create now".
    await page.getByRole('tab', {name: /^Channel/}).first().evaluate((element) => element.click());
    await page.getByRole('button', {name: 'More add options'}).evaluate((element) => element.click());
    await page.getByRole('menuitem', {name: 'Add recurring todo…'}).evaluate((element) => element.click());
    const recurringForm = page.locator('.shared-todo-recurring-form');
    const seriesMessage = `E2E recurring todo ${Date.now()}`;
    await recurringForm.getByRole('textbox', {name: 'Todo', exact: true}).fill(seriesMessage, {force: true});
    await recurringForm.getByLabel('Repeat unit').selectOption('weekly', {force: true});
    // The form defaults to today's weekday, in the schedule timezone.
    await recurringForm.locator('[aria-pressed="true"]').waitFor();
    const start = recurringForm.getByLabel('Start date');
    const nextWeek = new Date(`${await start.inputValue()}T12:00:00Z`);
    nextWeek.setUTCDate(nextWeek.getUTCDate() + 7);
    await start.fill(nextWeek.toISOString().slice(0, 10), {force: true});
    await recurringForm.getByRole('button', {name: 'Add', exact: true}).evaluate((element) => element.click());
    await recurringForm.waitFor({state: 'detached', timeout: 15_000});
    const showRecurring = page.getByRole('button', {name: /^Show recurring \(/});
    if (await showRecurring.count()) {
        await showRecurring.evaluate((element) => element.click());
    }
    const recurringItem = page.locator('.shared-todo-recurring-item').filter({hasText: seriesMessage});
    await recurringItem.waitFor({timeout: 15_000});
    await recurringItem.getByRole('button', {name: 'Recurring todo actions'}).evaluate((element) => element.click());
    await recurringItem.getByRole('menuitem', {name: 'Create now'}).evaluate((element) => element.click());
    const instance = page.locator('.shared-todo-item').filter({hasText: seriesMessage});
    await instance.getByRole('button', {name: 'Show recurring series'}).waitFor({timeout: 15_000});
    await page.getByRole('button', {name: 'Hide recurring'}).evaluate((element) => element.click());
    await recurringItem.waitFor({state: 'detached'});
    await instance.getByRole('button', {name: 'Show recurring series'}).evaluate((element) => element.click());
    await page.locator('.shared-todo-recurring-item--highlighted').filter({hasText: seriesMessage}).waitFor();
    await page.waitForFunction((element) => document.activeElement === element, await recurringItem.elementHandle());
    ok = pluginErrors.length === 0;
} catch (error) {
    console.error(`web app check: ${error.message}`);
} finally {
    await page.screenshot({path: `${artifacts}/web-app.png`, fullPage: true}).catch(() => {});
    const fs = await import('node:fs');
    fs.writeFileSync(`${artifacts}/browser-console.log`, consoleLines.join('\n') + '\n');
    await browser.close();
}

if (pluginErrors.length) {
    console.error('errors from the plugin bundle:\n' + pluginErrors.join('\n'));
}
if (!ok) {
    process.exit(1);
}
console.log('web app renders the plugin sidebar');
