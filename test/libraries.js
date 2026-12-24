// Answers each request with a new value from libraries that many servers use,
// most of which keep random bytes of their own for a while.
const get = async (name) => import(name);
(async () => {
  const [nanoid3, nanoid5, nanoid6, uuid8, uuid11, uuid14, uid] = await Promise.all(["nanoid3", "nanoid5", "nanoid", "uuid8", "uuid11", "uuid", "uid/secure"].map(get));
  const { Server } = require("socket.io"), minified = process.env.MINIFIED ? require("./minified.js") : null;
  const make = minified ? { "nanoid 5, minified": () => minified.nanoid() } : {
    "nanoid 3": () => nanoid3.nanoid(),
    "nanoid 5": () => nanoid5.nanoid(),
    "nanoid 6": () => nanoid6.nanoid(),
    "uuid 8 v4": () => uuid8.v4(),
    "uuid 11 v4": () => uuid11.v4(),
    "uuid 11 v7": () => uuid11.v7().slice(14), // the rest is the time
    "uuid 14 v7": () => uuid14.v7().slice(14),
    "uid": () => uid.uid(32),
    "socket.io session": () => io.engine.generateId(),
  };
  const server = require("node:http").createServer((_, answer) => answer.end(JSON.stringify(Object.fromEntries(Object.entries(make).map(([name, one]) => [name, one()])))));
  const io = new Server(server);
  server.listen(8080);
})();
