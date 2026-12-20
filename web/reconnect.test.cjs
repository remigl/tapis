const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');

const noop = () => {};
const element = {addEventListener:noop, classList:{toggle:noop,add:noop,remove:noop}, dataset:{}, setSelectionRange:noop};
const frames = [];
class Socket {
  static OPEN = 1;
  readyState = 1;
  close() {}
  send(frame) { frames.push(frame); }
}
const env = {
  document:{querySelector:()=>element, querySelectorAll:()=>[], documentElement:{}, body:element, visibilityState:'visible', addEventListener:noop},
  window:{addEventListener:noop}, navigator:{language:'fr'}, location:{host:'pc.example.ts.net',hash:''},
  localStorage:{getItem:k=>k==='tapis.device'?'{"id":"test","key":"demo"}':null,setItem:noop},
  crypto:{getRandomValues:noop}, btoa:()=> 'session-test', WebSocket:Socket,
  setTimeout:noop,clearTimeout:noop,setInterval:noop,clearInterval:noop,cancelAnimationFrame:noop,
  TextEncoder:class {encode(){return new Uint8Array(1)}}, performance:{now:()=>1}
};

const script = fs.readFileSync(__dirname + '/static/app.js', 'utf8');
vm.runInNewContext(script + '\n' + `ws.onopen();
ws.onmessage({data:'{"t":"ok"}'});
mods.ctrl=2;
pending.mx=17;
dragging=true;
dropConnection();
send({t:'text',s:'discard'});
send({t:'key',k:'a'});
send({t:'move',x:20});
connect();
ws.onopen();
ws.onmessage({data:'{"t":"ok"}'});
flushPending();
if (pending.mx || dragging || mods.ctrl) throw Error('stale gesture');`, env);
assert.deepEqual(frames.map(f=>JSON.parse(f).t), ['auth','prefs','auth','prefs']);
