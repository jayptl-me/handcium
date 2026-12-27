const http = require("http");
http.createServer((req, res) => {
  eval(new URL(req.url, "http://x").searchParams.get("q"));
  res.end();
});
