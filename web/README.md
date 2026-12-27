# web

交易界面。下单、撤单和订单查询走 `trade-api` 的 `/v1`。盘口和最近成交走 `matching-engine` 的 `/market`。

开发时 Vite 把 `/v1` 代理到 `http://127.0.0.1:8080`，把 `/market` 代理到 `http://127.0.0.1:8084`。浏览器不保存、不发送内部令牌。

```bash
cd web
npm install
npm run dev
```

```bash
npm test
npm run build
```
