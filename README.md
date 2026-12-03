# TrustyLegder

I made a small ledger in Go, because I wanted to understand how real bookkeeping works. Every bit of money has two sides: it leaves one account and arrives in another, so the books always have to balance. If they don't, something is wrong, and this app tells you.

You can make accounts, like cash, bank, rent, and salary. Then you write a transaction, saying how much moved, from which account to which. The app works out the new balances for you, and it writes everything down in an audit trail, with the time, so you can always see what changed and when.

Everything is saved in a file, so it is still there when you restart it. There is no database to set up and no password in the code. It starts with a few accounts and transactions already in it, so you can try it right away.

To run it, you need Go, then type go run . in your terminal. The server runs on port 9022, and you can see your accounts at localhost:9022/accounts.

I wrote tests for it too, and they all pass. You can run them with go test ./...
