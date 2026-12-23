// Answers each request with a new value from libraries that many servers use,
// some of which keep random bytes of their own for a while.
const { nanoid } = require("nanoid"), { v4, v7 } = require("uuid"), { Server } = require("socket.io");
const server = require("node:http").createServer((_, answer) => answer.end(JSON.stringify({
  "nanoid": nanoid(),
  "uuid v4": v4(),
  "uuid v7": v7().slice(14), // the rest is the time
  "socket.io session": new URLSearchParams({ sid: io.engine.generateId() }).get("sid"),
})));
const io = new Server(server);
server.listen(8080);
