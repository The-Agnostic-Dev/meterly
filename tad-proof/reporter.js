// Written by TAD: one line per result for TAD to read, and the recordings
// under names a person can read.
const fs = require('fs');
const path = require('path');
const plain = (s) => String(s || '').replace(/\u001b\[[0-9;]*m/g, '');

module.exports = class {
  onBegin() {
    this.done = [];
  }
  onTestEnd(test, result) {
    let page = '';
    for (const a of result.attachments) {
      if (a.name !== 'error-context') continue;
      try {
        page = a.body ? a.body.toString() : fs.readFileSync(a.path, 'utf8');
      } catch {}
      const shot = page.match(/\x60{3}yaml\n([\s\S]*?)\n\x60{3}/);
      page = shot ? shot[1] : '';
    }
    this.done.push({ title: test.title, files: result.attachments });
    console.log('tad-proof: ' + JSON.stringify({
      title: test.title,
      ok: result.status === 'passed',
      error: plain(result.error && result.error.message).slice(0, 1500),
      line: (result.error && result.error.location && result.error.location.line) || 0,
      page: plain(page).slice(0, 4000),
    }));
  }
  onError(error) {
    console.log('tad-proof: ' + JSON.stringify({ title: '', ok: false, error: plain(error.message).slice(0, 1500) }));
  }
  onEnd() {
    fs.mkdirSync('recording', { recursive: true });
    this.done.forEach((t, i) => {
      const name = (i + 1) + '-' + t.title.toLowerCase().replace(/[^a-z0-9]+/g, '-').slice(0, 60);
      for (const a of t.files) {
        if (!a.path || !fs.existsSync(a.path) || !/^(video|image)\//.test(a.contentType)) continue;
        fs.copyFileSync(a.path, path.join('recording', name + path.extname(a.path)));
      }
    });
  }
  printsToStdio() {
    return true;
  }
};
