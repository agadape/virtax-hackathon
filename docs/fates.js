// A lighthouse in the desert, where a story comes along. There the machine that writes it is
// copied into eight, and each copy sets out with a lantern. Its way over the sand is drawn from
// the words that it wrote: the same words, the same footsteps. It is night with virtax alone,
// and the day breaks with forkaudit.
const $ = (id) => document.getElementById(id), still = matchMedia("(prefers-reduced-motion: reduce)").matches;
const { stories } = await (await fetch("fates.json")).json();
const clamp = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x)), mix = (a, b, t) => a + (b - a) * t, ease = (a, b, x) => { const t = clamp((x - a) / (b - a)); return t * t * (3 - 2 * t); };
const N = 8, COME = 3.6, GO = 4.5, WALK = 6.5; // seconds: until the copying, until the eight set out, and how long they walk

// ---- ways over the sand, seen from above: x to the right, z towards us, the lighthouse at 0, 0
const stir = (text, i) => { let h = 2166136261 ^ (i * 40503); for (const c of text) h = Math.imul(h ^ c.charCodeAt(0), 16777619); h ^= h >>> 15; h = Math.imul(h, 2246822507); return ((h ^ (h >>> 13)) >>> 0) / 4294967296; };
function way(from, to, bend, text) {
  const dx = to[0] - from[0], dz = to[1] - from[1], long = Math.hypot(dx, dz), points = [];
  for (let i = 0; i <= 160; i++) {
    const t = i / 160, off = bend * Math.sin(Math.PI * t) * (Math.sin(t * (3 + 4 * stir(text, 1)) + 6.3 * stir(text, 2)) + .5 * Math.sin(t * (9 + 5 * stir(text, 3)) + 6.3 * stir(text, 4)));
    points.push([from[0] + dx * t - dz / long * off, from[1] + dz * t + dx / long * off]);
  }
  let sum = 0; const far = points.map((p, i) => sum += i ? Math.hypot(p[0] - points[i - 1][0], p[1] - points[i - 1][1]) : 0);
  return { long: sum, at(s) { let i = 1; while (i < 160 && far[i] < s) i++; const k = clamp((s - far[i - 1]) / (far[i] - far[i - 1] || 1)), a = points[i - 1], b = points[i]; return [mix(a[0], b[0], k), mix(a[1], b[1], k), Math.atan2(b[1] - a[1], b[0] - a[0])]; } };
}

// ---- the picture
const NOISE = `float h1(vec2 p){p=fract(p*vec2(123.34,456.21));p+=dot(p,p+45.32);return fract(p.x*p.y);}float vn(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*f*(f*(f*6.-15.)+10.);return mix(mix(h1(i),h1(i+vec2(1,0)),f.x),mix(h1(i+vec2(0,1)),h1(i+vec2(1,1)),f.x),f.y);}float fb(vec2 p){return vn(p)*.5+vn(p*2.03+7.)*.27+vn(p*4.1+3.)*.15+vn(p*8.3)*.08;}
uniform vec4 box;const vec3 MOON=vec3(-.70,.42,-.58),SUN=vec3(.86,.24,-.45);`;
function world(gl) {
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
        else if (v instanceof Float32Array) gl.uniform4fv(place(n), v);
        else gl[`uniform${v.length}f`](place(n), ...v);
      }
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    };
  };
  const texture = () => { const t = gl.createTexture(); gl.bindTexture(gl.TEXTURE_2D, t); for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]]) gl.texParameteri(gl.TEXTURE_2D, k, v); return t; };
  const map = (w, h) => { const t = texture(), f = gl.createFramebuffer(); gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA16F, w, h); gl.bindFramebuffer(gl.FRAMEBUFFER, f); gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, t, 0); return { t, f, w, h }; };

  // r how high the sand is, g its colour
  const dunes = pass(`float dune(vec2 x,float f,float w){float s=x.y*f+x.x*f*.22+w*(fb(x*f*.45+w)-.5)*1.5;float k=floor(s),t=s-k;float a=vn(vec2(x.x*f*.6+k*7.3,k*3.1+w));t=t<.7?pow(t/.7,1.5):pow((1.-t)/.3,1.12);return t*(.25+.75*a);}
   void main(){vec2 x=mix(box.xy,box.zw,u);float r=length(x*vec2(.8,1.));float d=.55*fb(x*.16+3.)+.34*dune(x*mat2(.9,-.42,.42,.9),.30,2.1)+smoothstep(17.,40.,r)*1.9*dune(x*mat2(.94,.34,-.34,.94),.085,2.3);d*=mix(.35,1.,smoothstep(1.,6.,r));
   o=vec4(d+.035*pow(.5+.5*sin(x.x*3.1+x.y*1.5+8.*fb(x*.35)),1.6),fb(x*1.9+4.)*.8+h1(floor(x*40.))*.2,0.,1.);}`);
  // what the dunes and the tower keep the moon [r] and the sun [g] from
  const shade = pass(`uniform sampler2D D;float h(vec2 x){return texture(D,(x-box.xy)/(box.zw-box.xy)).r;}
   float s(vec2 x,vec3 l){l=normalize(l);float y=h(x),r=1.,q=.12;for(int i=0;i<22;i++){r=min(r,1.-smoothstep(0.,.05+q*.06,h(x+l.xz*q)-y-.02-l.y*q));q*=1.27;}
    vec2 e=l.xz/length(l.xz);float a=-dot(x,e),c=abs(x.x*e.y-x.y*e.x),up=a*l.y/length(l.xz);if(a>0.)r*=1.-(1.-smoothstep(0.,.10+a*.03,c-mix(1.15,.72,min(up/7.6,1.))))*(1.-smoothstep(8.6,9.4,up));return r;}
   void main(){vec2 x=mix(box.xy,box.zw,u);o=vec4(s(x,MOON),s(x,SUN),0.,1.);}`);
  const view = pass(`uniform sampler2D D,S,T;uniform vec3 eye;uniform vec4 lens;uniform vec2 tilt,px;uniform float t,dawn,flash,ring,turn;uniform vec4 w[${N + 1}],p[${N + 1}];
   float H(vec2 x){vec2 v=(x-box.xy)/(box.zw-box.xy);return texture(D,v).r-texture(T,v).r*.20+texture(T,v).g*.09;}
   vec3 aces(vec3 x){return clamp((x*(2.51*x+.03))/(x*(2.43*x+.59)+.14),0.,1.);}
   float seg(vec2 q,vec2 a,vec2 b){vec2 d=b-a;return length(q-a-d*clamp(dot(q-a,d)/dot(d,d),0.,1.));}
   float beam(vec2 x){float a=atan(x.y,x.x)-turn;a=mod(a+1.5708,3.14159)-1.5708;return a;}
   vec3 sky(vec3 d){float y=max(d.y,0.);vec3 n=mix(vec3(.055,.095,.26),vec3(.006,.012,.05),smoothstep(0.,.42,y));vec2 g=d.xz/(abs(d.y)+.35)*95.,i=floor(g);float s=h1(i);n+=vec3(.75,.85,1.)*smoothstep(.988,1.,s)*smoothstep(.42,.05,length(fract(g)-.5))*(.6+.4*sin(t*2.+s*900.))*1.3;
    float c=max(dot(d,normalize(SUN*vec3(1.,.22,1.))),0.);vec3 a=mix(vec3(1.45,.62,.26),vec3(.17,.22,.42),smoothstep(-.02,.34,y));a+=vec3(1.5,.62,.18)*pow(c,7.)*.55;return mix(n,a,dawn);}
   // the tower: how far it is, and what it is made of
   vec2 tower(vec3 q){q.xy=mat2(.9976,.0698,-.0698,.9976)*q.xy;float r=length(q.xz),b=max((r-mix(1.16,.70,clamp(q.y/7.4,0.,1.)))*.98,abs(q.y-3.4)-4.);vec2 m=vec2(b,1.);
    float g=max(r-1.08,abs(q.y-7.45)-.09);g=min(g,max(abs(r-1.02)-.025,abs(q.y-7.95)-.035));if(g<m.x)m=vec2(g,2.);
    float l=max(r-.52,abs(q.y-8.1)-.58);if(l<m.x)m=vec2(l,3.);float k=max(length(q-vec3(0.,8.55,0.))-.70,8.64-q.y);k=min(k,max(r-.05,abs(q.y-9.4)-.32));if(k<m.x)m=vec2(k,2.);return m;}
   vec3 fire(vec3 x,vec3 n){vec3 c=vec3(0.);for(int i=0;i<${N + 1};i++){vec3 l=w[i].xyz-x;float d=dot(l,l);c+=vec3(3.6,1.35,.30)*w[i].w*(max(dot(n,normalize(l)),0.)*.85+.15)/(.30+d*d*.13)*(.88+.12*sin(t*9.+float(i)*2.4)*sin(t*5.3+float(i)));}return c;}
   void main(){
    vec2 s=(u-.5)*vec2(lens.x,1.)*lens.y;s.y+=lens.z;vec3 d=normalize(vec3(s.x,-tilt.y+s.y*tilt.x,-tilt.x-s.y*tilt.y));vec3 c=sky(d);float far=1e4;
    vec3 fog=mix(vec3(.050,.088,.235),vec3(1.18,.56,.28),dawn);
    // dunes behind the last ones
    for(int i=0;i<3;i++){float f=float(i),y=.030-.013*f+.030*fb(vec2(d.x/-d.z*(4.+f*2.)+f*17.,f))-.018;c=mix(c,mix(fog,fog*mix(.93,.70,f/2.),smoothstep(-.075,.015,d.y)),smoothstep(0.,.0022,y-d.y));}
    if(d.y<-.012){
     float a=(2.6-eye.y)/d.y,b=(-.35-eye.y)/d.y,e=a,g=(b-a)/30.;bool in_=false;for(int i=0;i<30;i++){vec3 x=eye+d*e;if(x.y<H(x.xz)){in_=true;break;}e+=g;}
     if(in_){a=e-g;for(int i=0;i<6;i++){float m=(a+e)*.5;vec3 x=eye+d*m;if(x.y<H(x.xz))e=m;else a=m;}}
     vec3 x=eye+d*e;vec2 v=(x.xz-box.xy)/(box.zw-box.xy);
     if(v.x>0.&&v.x<1.&&v.y>0.&&v.y<1.){far=e;
      float k=max(.045,e*.0016);vec3 n=normalize(vec3(H(x.xz-vec2(k,0.))-H(x.xz+vec2(k,0.)),2.*k,H(x.xz-vec2(0.,k))-H(x.xz+vec2(0.,k))));
      vec3 tone=mix(vec3(.60,.245,.085),vec3(.86,.41,.155),texture(D,v).g);vec2 sh=texture(S,v).rg;vec4 tr=texture(T,v);tone*=1.-.42*tr.r;
      float m=max(dot(n,normalize(MOON)),0.)*sh.r,q=max(dot(n,normalize(SUN)),0.)*sh.g;
      vec3 night=tone.ggg*vec3(.20,.38,.92)*(1.5*m*m+.45*m+.11),day=tone*(vec3(3.6,1.85,.86)*q+vec3(.34,.26,.34)*(.6+.4*n.y));
      vec3 y=mix(night,day,dawn);
      float r=length(x.xz),z=beam(x.xz);vec3 to=normalize(vec3(-x.x,7.5,-x.z));float lit=max(dot(n,to),0.);
      y+=tone*vec3(3.3,2.75,1.9)*lit*exp(-z*z*mix(36.,60.,smoothstep(4.,25.,r)))*smoothstep(2.,8.,r)*exp(-r*.030)*mix(1.,.16,dawn);
      y+=tone*vec3(3.6,2.3,1.1)*(lit*.5+.1)*(1.6/(1.+r*r*.10)*mix(.55,.2,dawn)+flash*1.5/(1.+r*r*.016));
      y+=tone*vec3(4.,3.,1.8)*exp(-pow((r-ring)*1.5,2.))*step(.01,ring)*exp(-ring*.09)*2.2;
      y+=fire(x+vec3(0.,.04,0.),n)*(tone+.06)*.62;
      float st=fb(vec2(x.x*.35-t*1.2,x.z*1.4+fb(x.xz*.2)*3.));y=mix(y,mix(vec3(.10,.17,.38),vec3(1.1,.62,.34),dawn),smoothstep(.56,.85,st)*.20);
      c=mix(y,fog,1.-exp(-pow(max(e-20.,0.)*.021,1.7)));c=mix(c,fog,smoothstep(.70,.97,max(abs(v.x*2.-1.),1.-v.y)));}
    }
    // the tower
    vec2 f=vec2(eye.x,eye.z);float along=-dot(f,d.xz)/dot(d.xz,d.xz);if(length(f+d.xz*along)<2.4){float e=max(along-4.,0.);vec2 m;bool on=false;for(int i=0;i<54;i++){m=tower(eye+d*e);if(m.x<.004*e*.2){on=true;break;}e+=m.x*.9;if(e>along+5.)break;}
     if(on&&e<far){far=e;vec3 x=eye+d*e;vec2 k=vec2(.012,0.);vec3 n=normalize(vec3(tower(x+k.xyy).x-tower(x-k.xyy).x,tower(x+k.yxy).x-tower(x-k.yxy).x,tower(x+k.yyx).x-tower(x-k.yyx).x));
      if(m.y>2.5)c=vec3(5.2,3.9,2.2)*(1.+flash*2.)*(.75+.25*smoothstep(.2,.9,abs(n.z)));
      else{float a=atan(x.z,x.x),b=step(.5,fract(x.y*.27+.12));vec3 tone=m.y>1.5?vec3(.16,.10,.08):mix(vec3(.80,.72,.60),vec3(.52,.10,.05),b);tone*=.62+.5*fb(vec2(a*3.,x.y*1.3));tone=mix(tone,vec3(.62,.30,.12),smoothstep(1.5,.0,x.y+fb(vec2(a*2.,1.))*.8)*.8);
       float win=m.y<1.5?(1.-smoothstep(.10,.13,abs(x.x-(x.y>4.5?-.06:.0))))*(1.-smoothstep(.20,.24,abs(fract((x.y-.4)/2.35)-.5)*2.35))*step(1.5,x.y)*step(x.y,6.9)*step(0.,x.z):0.;
       c=mix(tone*vec3(.20,.36,.86)*(1.5*max(dot(n,normalize(MOON)),0.)+.20+.25*pow(1.-abs(dot(n,d)),3.)),tone*(vec3(3.2,1.7,.8)*max(dot(n,normalize(SUN)),0.)+vec3(.36,.29,.38)),dawn);c+=fire(x,n)*tone*.5;c+=tone*vec3(3.,1.9,.9)*smoothstep(6.2,7.4,x.y)*max(-n.y+.4,0.)*.5;c=mix(c,vec3(3.8,2.1,.8),win);
       c=mix(c,fog,1.-exp(-pow(max(e-20.,0.)*.021,1.7)));}}}
    // its light in the air
    for(int i=0;i<2;i++){float a=turn+3.14159*float(i);vec3 b=normalize(vec3(cos(a),-.012,sin(a))),o_=vec3(.56,8.1,0.)-eye;float q=dot(b,d),k=1./max(1.-q*q,.0008),m=(dot(o_,d)*q-dot(o_,b))*k;m=max(m,0.);float e=max(dot(o_+b*m,d),0.);if(e<far+1.){float g=length(o_+b*m-d*e),z=.16+m*.040;c+=vec3(1.,.80,.50)*exp(-g*g/(z*z))*(.42/(1.+m*.055))*exp(-m*.018)*smoothstep(0.,1.2,m+.3)*mix(1.,.22,dawn)*(.75+.5*fb(vec2(m*.35-t*.4,g*2.)));}}
    {vec3 o_=vec3(.56,8.1,0.)-eye;float g=length(o_-d*max(dot(o_,d),0.));c+=vec3(1.,.74,.42)*(.055/(g*g+.05)*(1.+flash*5.)+flash*.42*exp(-g*.30))*mix(1.,.5,dawn);}
    // those who walk, each with a lantern
    for(int i=0;i<${N + 1};i++){if(w[i].w<.02)continue;float big=abs(p[i].z);vec2 q=vec2((u.x-p[i].x)*lens.x*sign(p[i].z),u.y-p[i].y)/big;float a=w[i].w,st=sin(p[i].w),z=px.y/big*.9+.004;q.y-=abs(cos(p[i].w))*.03;
     float y=clamp((q.y-.26)/.68,0.,1.),cloak=max(abs(q.x+.05*(1.-y)*(1.-y)+.015*st*(1.-y))-mix(.255,.125,pow(y,.75)),max(.26+.03*sin(q.x*16.+p[i].w)-q.y,q.y-.97))*.9;
     float k=min(cloak,length((q-vec2(.015,1.06))*vec2(1.,.88))-.125);k=min(k,seg(q,vec2(.05,.84),vec2(.36,.80))-.036);
     k=min(k,min(seg(q,vec2(-.05,.34),vec2(-.05+.17*st,.02+.07*max(-cos(p[i].w),0.))),seg(q,vec2(.05,.34),vec2(.05-.17*st,.02+.07*max(cos(p[i].w),0.))))-.045);
     float rim=smoothstep(-.10,.0,k)*smoothstep(-.12,.25,q.x);c=mix(c,mix(vec3(.010,.012,.032),vec3(.085,.030,.020),dawn)+vec3(1.5,.55,.13)*rim*.55,(1.-smoothstep(-z,z,k))*a);
     float l=length(q-vec2(.385,.66+.015*st));c+=vec3(1.,.42,.10)*(exp(-l*l*3.2)*.34+.022/(l*l+.016))*a*mix(1.,.75,dawn);c=mix(c,vec3(4.2,2.8,1.2),(1.-smoothstep(.052-z,.052+z,l))*a);}
    vec2 z=u-.5;c*=1.-.5*smoothstep(.30,.88,length(z*vec2(min(lens.x,1.4)*.8,1.05)));c=aces(c*.85);c=pow(c,vec3(.4545));c=mix(c,c*c*(3.-2.*c),.45);c+=(h1(floor(u/px)+fract(t)*91.)-.5)*.045;o=vec4(c,1.);}`);

  const trails = document.createElement("canvas"), pen = trails.getContext("2d", { willReadFrequently: false }), T = { t: texture() }; let D, S, box, cam, k = 1;
  return {
    size(w, h, dpr, from, till, ratio) {
      const sharp = Math.min(dpr, 1.5, Math.sqrt(1.35e6 / (w * h))) * ratio; gl.canvas.width = Math.round(w * sharp); gl.canvas.height = Math.round(h * sharp);
      const as = w / h, slim = clamp((1.15 - as) / .55), a = mix(.36, .47, slim), lens = .94;
      cam = { a, lens, as, eye: [0, mix(12.5, 21, slim), mix(24, 35, slim)], shift: ((from + till) / 2 / h - .5) * lens + mix(.035, .0, slim) };
      const fresh = [-40, -58, 40, 32]; if (!box) { box = fresh; D = map(1100, 1240); S = map(1100, 1240); dunes(D, { box }); shade(S, { box, D }); trails.width = 1500; trails.height = 1690; k = trails.width / (box[2] - box[0]); }
      return { as, slim, to: (x, y, z) => { const c = Math.cos(a), n = Math.sin(a), vy = y - cam.eye[1], vz = z - cam.eye[2], deep = -vy * n - vz * c, up = vy * c - vz * n; return [(x / deep / lens / as + .5) * w, (.5 - (up / deep - cam.shift) / lens) * h, h / deep / lens, 1 / deep / lens]; } };
    },
    clean() { pen.globalCompositeOperation = "source-over"; pen.fillStyle = "#000"; pen.fillRect(0, 0, trails.width, trails.height); pen.globalCompositeOperation = "lighter"; },
    // two feet that leave prints with a rim, red for how deep, green for what was thrown up
    step(x, z, turn, left) { const X = (x - box[0]) * k, Z = (z - box[1]) * k; pen.save(); pen.translate(X, Z); pen.rotate(turn); pen.translate(0, left ? -3.3 : 3.3); for (const [c, w, h] of [["#00a000", 6.4, 4.2], ["#600000", 5.2, 3.1], ["#a00000", 4, 2]]) { pen.fillStyle = c; pen.beginPath(); pen.ellipse(0, 0, w, h, 0, 0, 7); pen.fill(); } pen.restore(); },
    upload() { gl.bindTexture(gl.TEXTURE_2D, T.t); gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, trails); },
    draw(t, s) { const sway = still ? 0 : Math.sin(t * .17) * .5; view(null, { box, D, S, T, "w[0]": s.w, "p[0]": s.p, eye: [sway, cam.eye[1], cam.eye[2]], lens: [cam.as, cam.lens, cam.shift, 0], tilt: [Math.cos(cam.a), Math.sin(cam.a)], px: [1 / gl.canvas.width, 1 / gl.canvas.height], t, dawn: s.dawn, flash: s.flash, ring: s.ring, turn: s.turn }); },
  };
}
let land = null, ratio = 1;
try { land = world($("c").getContext("webgl2", { antialias: false, powerPreference: "high-performance" })); } catch (error) { console.error(error); }
$("c").addEventListener("webglcontextlost", () => { land = null; });

// ---- the story
$("eight").innerHTML = Array.from({ length: N }, (_, i) => `<li><button type="button" aria-pressed="false" aria-label="Copy ${i + 1}"><span>${i + 1}</span></button></li>`).join("");
const items = [...$("eight").children], buttons = items.map((e) => e.firstChild);
let which = 0, now, view, told, picked = -1, chosen = false, since = 0;
const alone = () => document.querySelector("input[name=way]:checked").value === "alone";
const cut = (text, n) => { const s = text.replace(/\s+/g, " ").trim(); if (s.length <= n) return s; const end = s.slice(0, n).search(/[.!?](?= [^.!?]*$)/); return end > n * .5 ? s.slice(0, end + 1) : s.slice(0, s.lastIndexOf(" ", n)).replace(/[,;:.]$/, "") + " ..."; };
const last = (text, n) => { const s = text.replace(/\s+/g, " ").trim(); const starts = [...s.matchAll(/(?:^|[.!?] )(?=\S)/g)].map((m) => m.index + (m.index ? 2 : 0)).filter((i) => s.length - i <= n); return starts.length ? s.slice(starts[0]) : "... " + s.slice(s.indexOf(" ", s.length - n) + 1); };

function fit() {
  const w = $("c").clientWidth, h = $("c").clientHeight, top = document.querySelector(".top"), from = top.offsetTop + top.offsetHeight, till = document.querySelector(".foot").offsetTop;
  view = land?.size(w, h, devicePixelRatio, from, till, ratio) ?? { as: w / h, slim: w < h ? 1 : 0, to: (x, y, z) => [w / 2 + x / 40 * w, h * .55 + z * 9, 10, .01] };
  if (now) lay();
}
// Whoever wrote the same goes the same way. The ways are spread so that each can be seen.
function lay() {
  const { after } = now, words = [...new Set(after)], order = [...words].sort((a, b) => stir(a, 9) - stir(b, 9)), slim = view.slim, wide = clamp(view.as / 1.6, .62, 1.12);
  now.come = way([mix(-7, -3, slim), mix(17, 25, slim)], [0, 1.5], mix(1.4, .8, slim), now.before);
  now.ways = words.map((text) => {
    const k = words.length > 1 ? order.indexOf(text) : 6, a = (-1 + 2 * (k + .5) / N) * mix(1.42, 1.25, slim), near = slim && k % 2 ? .66 : 1;
    return way([0, 1.2], [Math.sin(a) * mix(18.5 * wide, 9.4, slim) * mix(1, near, .3), 2.5 - Math.cos(a) * mix(17, 25, slim) * near], mix(1.5, .8, slim), text);
  });
  now.of = after.map((text) => words.indexOf(text)); now.trod = [0, ...words.map(() => 0)]; land?.clean();
}
function begin(quick) {
  const s = stories[which], r = s[alone() ? "alone" : "guarded"]; now = { ...r, night: alone(), start: performance.now() - (quick ? 1700 : 0), t: 0 }; told = 0; picked = -1; chosen = false;
  $("run").href = `https://github.com/agadape/virtax-hackathon/actions/runs/${s.run}`; $("said").classList.add("off"); $("eight").classList.add("off"); $("story").replaceChildren(); lay();
  if (still) { now.start = performance.now() - 1e5; tick(performance.now()); }
}
const tell = (...parts) => { const line = document.createElement("span"); line.append(...parts); $("story").replaceChildren(line); };
function read(i) {
  picked = i; since = now.t; buttons.forEach((b, j) => b.setAttribute("aria-pressed", j === i));
  const slim = innerWidth < 560, was = document.createElement("i"), is = document.createElement("span"), who = document.createElement("b");
  was.textContent = last(now.before, slim ? 60 : 95) + " "; who.textContent = `${i + 1}: `; is.textContent = cut(now.after[i], slim ? 85 : 125); tell(who, was, is);
}
const light = { w: new Float32Array(4 * (N + 1)), p: new Float32Array(4 * (N + 1)), dawn: 0, flash: 0, ring: 0, turn: 0 };
let trodden = 0, worn = false, sent = 0;
function tick(ms) {
  const t = now.t = (ms - now.start) / 1000, slim = view.slim, tall = 1.45 + slim * .3;
  // what it had written before it was copied comes word by word
  if (t < COME) { const words = last(now.before, innerWidth < 560 ? 110 : 150).split(" "), n = Math.ceil(words.length * clamp(t / (COME - .5))); if (n !== told) { told = n; const i = document.createElement("i"); i.textContent = words.slice(0, n).join(" "); tell(i); } }
  else if (picked < 0 && t > GO) { $("eight").classList.remove("off"); read(0); }
  if (t > GO + 2.2 && $("said").classList.contains("off")) { const n = now.ways.length; $("said").textContent = n === 1 ? "Eight copies. One story." : "Eight copies. Eight stories."; $("said").classList.remove("off"); }
  if (picked >= 0 && !chosen && !still && now.t - since > (now.night ? 1.7 : 3.2)) read((picked + 1) % N);
  // where everyone is, and the prints that they leave
  const walkers = [now.come, ...now.ways].map((w, i) => { const s = w.long * (i ? ease(GO - .2, GO + WALK, t) : clamp(t / COME)); return { s, w, on: i ? ease(GO - .3, GO + .3, t) : 1 - ease(COME - .35, COME, t) }; });
  light.w.fill(0); let fresh = false;
  walkers.forEach(({ s, w, on }, i) => {
    if (land) for (let n = now.trod[i]; n * .42 < s; n++) { const [x, z, a] = w.at(n * .42); land.step(x, z, a, n % 2); now.trod[i] = n + 1; fresh = true; }
    const [x, z, a] = w.at(s), at = view.to(x, .3, z), h = $("c").clientHeight, W = $("c").clientWidth; light.w.set([x + .4 * Math.sign(Math.cos(a) || 1), .95, z + .25, on], i * 4); light.p.set([at[0] / W, 1 - at[1] / h, at[3] * tall * (Math.cos(a) < 0 ? -1 : 1), still ? 0 : s * 7.5], i * 4);
    walkers[i].at = at;
  });
  worn ||= fresh || trodden !== now;
  if (land && worn && (still || trodden !== now || ms - sent > 90)) { land.upload(); trodden = now; worn = false; sent = ms; }
  const W = $("c").clientWidth;
  items.forEach((e, i) => { const at = walkers[now.of[i] + 1].at, one = now.ways.length === 1, gap = Math.min(40, (W - 40) / N), x = one ? clamp(at[0], gap * N / 2 + 8, W - gap * N / 2 - 8) + (i - 3.5) * gap : clamp(at[0], 24, W - 24); e.style.transform = `translate(${x.toFixed(1)}px,${(at[1] - at[2] * 1.45 * tall - 20).toFixed(1)}px)`; });
  light.dawn = now.night ? 0 : ease(GO + .5, GO + WALK - .5, t); const f = t - COME; light.flash = f < 0 ? 0 : Math.exp(-f * 2.6) * ease(0, .08, f); light.ring = f < 0 || f > 4 ? 0 : f * 11;
  light.turn = .5 + ms / 1000 * .42; land?.draw(still ? 8 : ms / 1000 % 1000, light);
}
let before = 0, slow = 0, count = 0;
function frame(ms) {
  requestAnimationFrame(frame); tick(ms); const took = ms - before; before = ms;
  if (took < 150) { slow += took; if (++count === 45) { if (slow / 45 > 21 && ratio > .55) { ratio *= .85; fit(); } slow = count = 0; } }
}
buttons.forEach((b, i) => { b.addEventListener("click", () => { chosen = true; read(i); }); b.addEventListener("pointerenter", (e) => { if (e.pointerType === "mouse") { chosen = true; read(i); } }); });
$("next").addEventListener("click", () => { which = (which + 1) % stories.length; begin(); });
document.addEventListener("change", () => begin(true));
addEventListener("resize", () => { fit(); if (still) tick(performance.now()); });
fit(); begin(); document.fonts?.ready.then(() => { fit(); if (still) tick(performance.now()); });
if (!still) requestAnimationFrame(frame);
window.fates = { at: (s) => { now.start = performance.now() - s * 1000; tick(performance.now()); }, get now() { return now; }, get ratio() { return ratio; }, get land() { return land; } };
