// Two prints in the sand, drawn from what two copies of one machine answered. The wind takes the
// old ones and leaves the new. It is night with virtax alone, and day with forkaudit.
const $ = (id) => document.getElementById(id), still = matchMedia("(prefers-reduced-motion: reduce)").matches;
const data = await (await fetch("values.json")).json();
const clamp = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x));
$("programs").insertAdjacentHTML("beforeend", data.programs.map((p, i) => `<label><input type="radio" name="program" value="${i}"${i ? "" : " checked"}><span>${p.name}</span></label>`).join(""));
if (data.run) $("run").href += `/runs/${data.run}`;
const chosen = (name) => document.querySelector(`input[name=${name}]:checked`).value;

// ---- the ground
const NOISE = `float h1(vec2 p){p=fract(p*vec2(123.34,456.21));p+=dot(p,p+45.32);return fract(p.x*p.y);}float vn(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*f*(f*(f*6.-15.)+10.);return mix(mix(h1(i),h1(i+vec2(1,0)),f.x),mix(h1(i+vec2(0,1)),h1(i+vec2(1,1)),f.x),f.y);}float fb(vec2 p){return vn(p)*.5+vn(p*2.03+7.)*.27+vn(p*4.1+3.)*.15+vn(p*8.3)*.08;}`;
// x and z in the sand: Alice's print is around -7, Bob's around 7, each 16 wide. box is what the maps cover.
const WHERE = `uniform vec4 box;uniform float front;vec2 at(vec2 u){return mix(box.xy,box.zw,u);}
float gone(vec2 x){return smoothstep(0.,2.6,front-x.x+(sin(x.y*.9)+sin(x.y*2.3+1.))*.5);}float come(vec2 x){return smoothstep(2.2,6.5,front-x.x+sin(x.y*1.3)*.7);}`;
const FIRES = 7;
function ground(gl) {
  if (!gl || !(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"))) return null;
  gl.getExtension("OES_texture_float_linear");
  const buffer = gl.createBuffer(); gl.bindBuffer(gl.ARRAY_BUFFER, buffer); gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW); gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
  const pass = (body) => {
    const p = gl.createProgram();
    for (const [kind, text] of [[gl.VERTEX_SHADER, `#version 300 es\nin vec2 a;out vec2 u;void main(){u=a*.5+.5;gl_Position=vec4(a,0.,1.);}`], [gl.FRAGMENT_SHADER, `#version 300 es\nprecision highp float;in vec2 u;out vec4 o;${NOISE}${body}`]]) {
      const s = gl.createShader(kind); gl.shaderSource(s, text); gl.compileShader(s); gl.attachShader(p, s);
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS) && !gl.isContextLost()) throw new Error(gl.getShaderInfoLog(s));
    }
    gl.bindAttribLocation(p, 0, "a"); gl.linkProgram(p);
    const places = {}, place = (n) => places[n] ??= gl.getUniformLocation(p, n);
    return (to, values) => {
      gl.useProgram(p); gl.bindFramebuffer(gl.FRAMEBUFFER, to?.f ?? null); gl.viewport(0, 0, to?.w ?? gl.canvas.width, to?.h ?? gl.canvas.height); let unit = 0;
      for (const [n, v] of Object.entries(values)) {
        if (v?.t) { gl.activeTexture(gl.TEXTURE0 + unit); gl.bindTexture(gl.TEXTURE_2D, v.t); gl.uniform1i(place(n), unit++); }
        else if (typeof v === "number") gl.uniform1f(place(n), v);
        else if (v instanceof Float32Array) gl.uniform3fv(place(n), v);
        else gl[`uniform${v.length}f`](place(n), ...v);
      }
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    };
  };
  const map = (w, h, half = true) => {
    const t = gl.createTexture(), f = gl.createFramebuffer(); gl.bindTexture(gl.TEXTURE_2D, t); gl.texStorage2D(gl.TEXTURE_2D, 1, half ? gl.RGBA16F : gl.RGBA8, w, h);
    for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]]) gl.texParameteri(gl.TEXTURE_2D, k, v);
    gl.bindFramebuffer(gl.FRAMEBUFFER, f); gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, t, 0); return { t, f, w, h };
  };
  const drop = (m) => { if (m) { gl.deleteTexture(m.t); gl.deleteFramebuffer(m.f); } };

  const ridges = pass(`uniform vec3 m[15];uniform vec4 k;uniform vec2 c;void main(){vec2 p=u*2.-1.,q=p-c;q+=(vec2(fb(p*1.7+k.w),fb(p*1.7+k.w+9.))-.5)*.2;float dn=1.-smoothstep(-.8,.05,q.y);q.x+=k.y*q.y*dn;float r=length(vec2(q.x,q.y*mix(.8,.2,dn)));r=mix(r,.26-(p.y+.6)*.95+.3*q.x*q.x,1.-smoothstep(-.92,-.5,p.y));
   float ph=6.28318*r*k.x+k.z*atan(q.y,q.x);for(int i=0;i<15;i++)ph+=m[i].z*atan(p.y-m[i].y,p.x-m[i].x);
   float s=fract(ph/6.28318),g=s<.62?pow(s/.62,1.25):pow((1.-s)/.38,.85);g=mix(g,.5-.5*cos(ph),.35);g*=.62+.55*fb(p*9.+k.w);g*=.7+.3*smoothstep(.3,.5,fb(p*4.+k.w+20.));
   float e=length(p/vec2(.74,.95))+(fb(p*5.+k.w)-.5)*.2;o=vec4(g,1.-smoothstep(.8,1.,e),0.,1.);}`);
  const soft = pass(`uniform sampler2D S;void main(){vec4 c=vec4(0.);float w=0.;for(int y=-2;y<=2;y++)for(int x=-2;x<=2;x++){float k=exp(-float(x*x+y*y)*.42);c+=texture(S,u+vec2(x,y)/900.)*k;w+=k;}o=c/w;}`);
  const dunes = pass(WHERE + `float dune(vec2 x,float f,float w){float s=x.y*f+x.x*f*.22+w*(fb(x*f*.45+w)-.5)*1.5;float k=floor(s),t=s-k;float a=vn(vec2(x.x*f*.6+k*7.3,k*3.1+w));t=t<.7?pow(t/.7,1.5):pow((1.-t)/.3,1.12);return t*(.25+.75*a);}
   void main(){vec2 x=at(u);float r=max(abs(x.x)*.62-1.5,length(x*vec2(.52,.92))),w=fb(x*.35);float d=.2*fb(x*.22+3.)+smoothstep(8.5,19.,r)*(.55*dune(x*mat2(.9,-.42,.42,.9),.21,2.1)+2.0*dune(x*mat2(.94,.34,-.34,.94),.085,2.3));
   o=vec4(d,.045*pow(.5+.5*sin(x.x*3.4+x.y*1.7+8.*w),1.6),fb(x*1.9+4.)*.8+h1(floor(x*50.))*.2,1.);}`);
  const rise = pass(WHERE + `uniform sampler2D D,A0,A1,B0,B1;uniform vec2 full;vec2 pr(sampler2D a,sampler2D b,vec2 x){vec2 v=vec2(x.x-(x.x<0.?-7.:7.),-x.y)/16.+.5;if(v.x<0.||v.y<0.||v.x>1.||v.y>1.)return vec2(0.);return x.x<0.?texture(a,v).rg:texture(b,v).rg;}
   void main(){vec2 x=at(u);vec4 d=texture(D,u);vec2 a=pr(A0,B0,x)*vec2(1.,(1.-gone(x))*full.x),b=pr(A1,B1,x)*vec2(1.,come(x)*full.y);float m=max(a.y,b.y);o=vec4(d.x+d.y*(1.-m)+(a.x*a.y+b.x*b.y)*.42-.07*m,m,d.z,1.);}`);
  // light of the sun or the moon, its shadows, and that of the fires
  const light = pass(WHERE + `uniform sampler2D H;uniform vec2 night,cold,full;uniform vec3 fa[${FIRES}],fb0[${FIRES}],fc[${FIRES}],fd[${FIRES}];
   float h(vec2 x){return texture(H,(x-box.xy)/(box.zw-box.xy)).r;}
   vec3 burn(vec3 p,vec2 x,vec3 n,vec3 c){vec3 l=vec3(p.x-x.x,.62,p.y-x.y);float d=dot(l,l);return c*(max(dot(n,normalize(l)),0.)*.85+.15)/(.35+d*d*.22);}
   void main(){vec2 x=at(u),e=(box.zw-box.xy)/vec2(textureSize(H,0));vec4 k=texture(H,u);float dx=h(x+vec2(e.x,0.))-h(x-vec2(e.x,0.)),dz=h(x+vec2(0.,e.y))-h(x-vec2(0.,e.y));vec3 n=normalize(vec3(-dx/(2.*e.x),1.,-dz/(2.*e.y)));
   float g=come(x),ni=mix(night.x,night.y,g),co=mix(cold.x,cold.y,g);vec3 l=normalize(vec3(-.80,.40,-.52));float s=1.,q=.09*(1.+h1(gl_FragCoord.xy)*.5);for(int i=0;i<13;i++){float y=k.r+.02+l.y*q;s=min(s,1.-smoothstep(0.,.05+q*.05,h(x+l.xz*q)-y));q*=1.32;}
   float lit=max(dot(n,l),0.)*s;vec3 sand=mix(vec3(.60,.245,.085),vec3(.86,.41,.155),k.b)*(.9+.2*vn(x*.7));
   vec3 day=sand*(vec3(2.75,2.02,1.22)*lit+vec3(.20,.155,.15)*(.6+.4*n.y)+vec3(.20,.10,.04)*(1.-s)*.5),dark=sand.ggg*vec3(.20,.38,.92)*(1.30*lit*lit+.35*lit+.12);
   vec3 c=mix(day,dark,ni),f=vec3(0.),warm=vec3(3.6,1.35,.30),chill=vec3(.35,1.5,4.4);bool left=x.x<0.;float g0=(1.-gone(x))*full.x,g1=g*full.y;
   if(abs(abs(x.x)-7.)<9.&&abs(x.y)<10.)for(int i=0;i<${FIRES};i++){vec3 a=left?fa[i]:fc[i],b=left?fb0[i]:fd[i];if(g0>.01)f+=burn(a,x,n,left?warm:mix(warm,chill,cold.x))*g0*mix(.30,1.,night.x);if(g1>.01)f+=burn(b,x,n,left?warm:mix(warm,chill,cold.y))*g1*mix(.30,1.,night.y);}
   c+=f*(sand+.08)*.40;o=vec4(sqrt(clamp(c/6.,0.,1.)),1.);}`);
  const view = pass(WHERE + `uniform sampler2D H,L;uniform vec3 eye;uniform vec4 lens;uniform vec2 tilt,night,cold,full,px;uniform float t,blow;uniform vec3 fa[${FIRES}],fb0[${FIRES}],fc[${FIRES}],fd[${FIRES}];
   vec3 aces(vec3 x){return clamp((x*(2.51*x+.03))/(x*(2.43*x+.59)+.14),0.,1.);}
   void main(){vec2 s=(u-.5)*vec2(lens.x,1.)*lens.y;s.y+=lens.z;vec3 d=normalize(vec3(s.x,-tilt.x+s.y*tilt.y,-tilt.y-s.y*tilt.x));vec2 x=eye.xz-d.xz*eye.y/d.y;for(int i=0;i<4;i++){float y=texture(H,(x-box.xy)/(box.zw-box.xy)).r;x=eye.xz+d.xz*(y-eye.y)/d.y;}
   vec2 v=(x-box.xy)/(box.zw-box.xy);vec3 c=texture(L,v).rgb;c*=c*6.;float g=come(x),ni=mix(night.x,night.y,g),g0=(1.-gone(x))*full.x,g1=g*full.y;bool left=x.x<0.;
   vec3 warm=vec3(3.6,1.35,.30),chill=vec3(.35,1.5,4.4);for(int i=0;i<${FIRES};i++){vec3 a=left?fa[i]:fc[i],b=left?fb0[i]:fd[i];float fl=.82+.18*sin(t*(7.+float(i))+float(i)*2.4)*sin(t*4.3+float(i));vec2 p=x-a.xy,q=x-b.xy;
    c+=((left?warm:mix(warm,chill,cold.x))*exp(-dot(p,p)*26.)*g0*mix(.7,1.,night.x)+(left?warm:mix(warm,chill,cold.y))*exp(-dot(q,q)*26.)*g1*mix(.7,1.,night.y)+vec3(1.)*(exp(-dot(p,p)*150.)*g0+exp(-dot(q,q)*150.)*g1)*2.)*fl*1.5;}
   // sand that runs over the ground, and the gust
   float st=fb(vec2(x.x*.35-t*1.5,x.y*1.5+fb(x*.2)*3.));vec3 dust=mix(vec3(1.05,.66,.34),vec3(.10,.17,.38),ni);c=mix(c,dust,smoothstep(.56,.85,st)*.22);
   if(blow>0.){float z=x.x-front,w=exp(-z*z*(z>0.?.35:.035)),a=fb(vec2(x.x*.32-t*5.,x.y*.42+sin(x.x*.4)*.4)),b=fb(vec2(x.x*.9-t*13.,x.y*3.4));c=mix(c,dust*(.45+1.1*a+.35*b),clamp(w*(.35+1.25*a+.5*(b-.4)),0.,.97)*blow);}
   vec2 z=u-.5;c*=1.-.62*smoothstep(.28,.85,length(z*vec2(min(lens.x,1.4)*.8,1.05)));c=aces(c*.82);c=pow(c,vec3(.4545));c*=mix(vec3(1.07,.93,.80),vec3(1.),ni);c=mix(c,c*c*(3.-2.*c),.5);c+=(h1(floor(u/px)+fract(t)*91.)-.5)*.055;o=vec4(c,1.);}`);

  const flat = new Float32Array(FIRES * 3).fill(99), none = { t: map(1, 1).t, fires: flat };
  // what the wind takes [0] and what it leaves [1]
  const s = { a: [none, none], b: [none, none], night: [1, 1], cold: [0, 0], full: [0, 0], front: 40, blow: 0 };
  let D, H, L, box, cam, stale = true;
  const print = (text) => {
    // a password of Redis is 32 bytes. Anything else is stirred into as many.
    const b = /^[0-9a-f]{64}$/.test(text) ? text.match(/../g).map((x) => parseInt(x, 16)) : [...Array(32)].map((_, i) => { let h = 2166136261 ^ (i * 40503); for (const c of text) h = Math.imul(h ^ c.charCodeAt(0), 16777619); h ^= h >>> 15; h = Math.imul(h, 2246822507); return (h ^ (h >>> 13)) & 255; });
    const f = (i) => b[i % 32] / 255, m = new Float32Array(45), fires = new Float32Array(FIRES * 3), raw = map(720, 720), out = map(720, 720);
    for (let i = 0; i < 15; i++) { const a = f(i) * 6.283, r = .2 + .66 * Math.sqrt(f(i + 15)); m.set([Math.cos(a) * r * .7, Math.sin(a) * r * .9, i % 2 ? 1 : -1], i * 3); if (i < FIRES) fires.set([m[i * 3] * 8, -m[i * 3 + 1] * 8, 0], i * 3); }
    ridges(raw, { "m[0]": m, k: [16 + f(2) * 4, (f(4) - .5) * 1.7, Math.round(f(6) * 4) - 2, f(8) * 40], c: [(f(10) - .5) * .28, .1 + (f(12) - .5) * .26] }); soft(out, { S: raw }); drop(raw);
    return { ...out, fires };
  };
  const beside = (p, x) => p.fires.map((v, i) => i % 3 ? v : v + x);
  return {
    s, none,
    print, drop: (p) => { if (p !== none) drop(p); }, touch: () => { stale = true; },
    // sets the camera so that both prints fit, and says where they are on the screen
    size(w, h, dpr, from, till) {
      const sharp = Math.min(dpr, 1.5, Math.sqrt(2.1e6 / (w * h))); gl.canvas.width = Math.round(w * sharp); gl.canvas.height = Math.round(h * sharp);
      const as = w / h, slim = as < .8, a = slim ? .30 : .46, lens = .62, dist = Math.max((slim ? 13.4 : 14.6) / (lens * .5 * as), 16 * Math.cos(a) / (lens * (till - from) / h));
      cam = { a, lens, as, dist, shift: ((from + till) / 2 / h - .5) * lens };
      const c = Math.cos(a), n = Math.sin(a), eye = [0, dist * c, dist * n]; cam.eye = eye;
      const hit = (x, y) => { const sx = x * as * lens, sy = y * lens + cam.shift, d = [sx, -c + sy * n, -n - sy * c], k = eye[1] / -d[1]; return [eye[0] + d[0] * k, eye[2] + d[2] * k]; };
      const p = [hit(-.5, .5), hit(.5, .5), hit(-.5, -.5), hit(.5, -.5)], X = p.map((q) => q[0]), Z = p.map((q) => q[1]); box = [Math.min(...X) - 1.5, Math.min(...Z) - 1.5, Math.max(...X) + 1.5, Math.max(...Z) + 1.5];
      const bw = box[2] - box[0], bh = box[3] - box[1], k = Math.min(58, Math.sqrt(1.9e6 / (bw * bh)), 2048 / bw, 2048 / bh);
      for (const m of [D, H, L]) drop(m); D = map(Math.round(bw * k), Math.round(bh * k)); H = map(D.w, D.h); L = map(D.w, D.h, false); dunes(D, { box, front: 0 }); stale = true;
      return (x, z) => { const vy = -eye[1], vz = z - eye[2], deep = -(vy * c + vz * n), up = -(vz * c - vy * n) * 1; return [(x / deep / lens / as + .5) * w, (.5 - (up / deep - cam.shift) / lens) * h]; };
    },
    draw(t) {
      const both = { box, front: s.front, night: s.night, cold: s.cold, full: s.full, "fa[0]": beside(s.a[0], -7), "fb0[0]": beside(s.a[1], -7), "fc[0]": beside(s.b[0], 7), "fd[0]": beside(s.b[1], 7) };
      if (stale) { rise(H, { box, front: s.front, full: s.full, D, A0: s.a[0], A1: s.a[1], B0: s.b[0], B1: s.b[1] }); light(L, { ...both, H }); stale = false; }
      const sway = still ? 0 : Math.sin(t * .23) * .35;
      view(null, { ...both, H, L, eye: [sway, cam.eye[1], cam.eye[2]], lens: [cam.as, cam.lens, cam.shift, 0], tilt: [Math.cos(cam.a), Math.sin(cam.a)], px: [1 / gl.canvas.width, 1 / gl.canvas.height], t, blow: s.blow });
    },
  };
}
let sand = null;
try { sand = ground($("c").getContext("webgl2", { antialias: false, powerPreference: "high-performance" })); } catch (error) { console.error(error); }
$("c").addEventListener("webglcontextlost", () => { sand = null; settle(); });

// ---- where things stand
function fit() {
  const w = $("c").clientWidth, h = $("c").clientHeight, slim = w / h < .8, from = document.querySelector(".top").offsetTop + document.querySelector(".top").offsetHeight + 4, till = document.querySelector(".foot").offsetTop - (slim ? 112 : 100), to = sand?.size(w, h, devicePixelRatio, from, till) ?? ((x, z) => [w / 2 + x / 14.6 * w / 2, h * .5 + z * 9]);
  for (const [id, x] of [["alice", -7], ["bob", 7]]) {
    const [px, py] = to(x, 7.7), [side] = to(x + 6.2, 7.7), wide = Math.min(Math.abs(side - px) * 2, w / 2 - 24), mid = clamp(px, wide / 2 + 10, w - wide / 2 - 10);
    $(id).style.cssText = `width:${wide}px;transform:translate(${mid - wide / 2}px,${py + (slim ? 4 : 2)}px)`;
  }
}

// ---- asking
let shown = 0, alike = 0, run = null;
const now = () => { const p = data.programs[chosen("program")], way = chosen("way"); return { p, way, r: p[way] }; };
const word = (id, text) => { const e = $(id).querySelector("p"); e.textContent = text; e.classList.remove("off"); };
// what the agent itself reported of these copies: also what it did not repair
function report() {
  const { state, warnings = [] } = now().r.agent ?? {}, left = warnings.map((w) => w.replace(/^.*?\): (the agent)?/, (_, agent) => agent ? "it" : "")).join(". ");
  $("agent").textContent = state ? `The agent's report: ${state}. ${left ? left[0].toUpperCase() + left.slice(1) : "All that it found was repaired"}.` : "No agent in the machine.";
}
function settle() { // what the wind has not done yet is done at once
  if (!run) return;
  const { a, b, same, p, night, cold } = run; word("alice", a); word("bob", b); run = null;
  const what = p.value.replace("new ", ""); $("said").textContent = same ? `The same ${what}` : `Two ${what}s`; $("said").classList.remove("off");
  $("count").textContent = `${alike} of ${shown} the same. `;
  if (sand) { const s = sand.s; for (const k of ["a", "b"]) { if (s[k][0] !== s[k][1] && !(k === "b" && s.b[0] === s.a[0])) sand.drop(s[k][0]); } s.a[0] = s.a[1]; s.b[0] = s.b[1]; s.night = [night, night]; s.cold = [cold, cold]; s.full = [1, 1]; s.front = 60; s.blow = 0; sand.touch(); }
}
function ask() {
  settle();
  const { p, way, r } = now(); if (shown === r.alice.length) shown = alike = 0;
  const a = r.alice[shown], b = r.bob[shown], same = a === b; shown++; alike += same;
  const night = way === "alone" ? 1 : 0, cold = 1 - night; run = { a, b, same, p, night, cold, t: performance.now(), told: 0 };
  for (const id of ["alice", "bob"]) $(id).querySelector("p").classList.add("off"); $("said").classList.add("off");
  if (sand) { const s = sand.s; s.a[1] = sand.print(a); s.b[1] = same ? s.a[1] : sand.print(b); s.night[1] = night; s.cold[1] = cold; s.full[1] = 1; s.front = -40; }
  if (still || !sand) settle();
}
const edge = () => sand && $("c").clientWidth / $("c").clientHeight > .8 ? 24 : 15;
function frame(ms) {
  requestAnimationFrame(frame); step(ms);
}
function step(ms) {
  if (!sand) return;
  if (run) {
    const k = clamp((ms - run.t) / 2600), e = edge(), f = -e + (2 * e + 9) * k; sand.s.front = f; sand.s.blow = Math.sin(Math.PI * clamp(k * 1.04)) ** .35; sand.touch();
    if (f > 2 && run.told < 1) { run.told = 1; word("alice", run.a); }
    if (f > 15 && run.told < 2) { run.told = 2; word("bob", run.b); }
    if (k === 1) settle();
  }
  sand.draw(ms / 1000);
}
$("next").addEventListener("click", ask);
document.addEventListener("change", () => { settle(); shown = alike = 0; report(); ask(); });
addEventListener("resize", fit); report(); fit(); document.fonts?.ready.then(fit); ask();
if (still) { const once = () => sand?.draw(8); once(); addEventListener("resize", once); document.addEventListener("click", () => setTimeout(once)); document.addEventListener("change", () => setTimeout(once)); } else requestAnimationFrame(frame);
window.ground = { step, get sand() { return sand; } };
