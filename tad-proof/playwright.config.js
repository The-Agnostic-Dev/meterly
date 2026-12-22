// Written by TAD: records one video per "Done when" line.
module.exports = {
  testDir: '.',
  workers: 1,
  retries: 0,
  timeout: 90000,
  expect: { timeout: 10000 },
  outputDir: 'results',
  reporter: [['./reporter.js']],
  use: {
    baseURL: process.env.TAD_APP_URL,
    viewport: { width: 1280, height: 720 },
    video: { mode: 'on', size: { width: 1280, height: 720 } },
    screenshot: 'on',
    actionTimeout: 15000,
    launchOptions: { slowMo: 400 },
  },
};
