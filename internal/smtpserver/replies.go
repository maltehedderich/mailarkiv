package smtpserver

// reply is everything the server can say. The set is closed, so no address,
// path, or error text can reach a sender.
type reply string

const (
	replyGreeting   reply = "220 mailarkiv ESMTP"
	replyHello      reply = "250 mailarkiv"
	replyStartTLS   reply = "220 2.0.0 Ready to start TLS"
	replySenderOK   reply = "250 2.1.0 OK"
	replyRecipient  reply = "250 2.1.5 OK"
	replySendData   reply = "354 End data with <CR><LF>.<CR><LF>"
	replyArchived   reply = "250 2.0.0 Archived"
	replyOK         reply = "250 2.0.0 OK"
	replyCantVerify reply = "252 2.5.0 Can't check addresses."
	replyBye        reply = "221 2.0.0 Bye"

	// A sender keeps the message after a 4xx and tries again. A 5xx would
	// make it give up, so 502 refuses only commands that no message needs.
	replyNoEncryption reply = "451 4.7.0 Encryption is required. Use STARTTLS."
	// The same for a wrong address and a wrong network, so it doesn't tell a
	// stranger which addresses exist.
	replyNotAccepted  reply = "451 4.7.1 Address not accepted. Try again later."
	replyNotStored    reply = "451 4.3.0 The message wasn't stored. Try again later."
	replyStorageFull  reply = "452 4.3.1 Not enough storage. Try again later."
	replyOutOfOrder   reply = "451 4.5.1 Out of order. Try again later."
	replyUnreadable   reply = "451 4.5.2 Can't read the command. Try again later."
	replyNotSupported reply = "502 5.5.1 Not supported."
	// The sender delivers to the recipients so far, and to the rest with
	// another MAIL.
	replyTooManyRecipients reply = "452 4.5.3 Too many recipients."

	// The connection closes after each of these.
	replyTurnedAway         reply = "421 4.7.1 Not accepted from this network. Try again later."
	replyTooManyConnections reply = "421 4.3.2 Too many connections. Try again later."
	replyLineTooLong        reply = "421 4.5.2 Line too long. Try again later."
	replyTimedOut           reply = "421 4.4.2 Timed out. Try again later."
	replyShuttingDown       reply = "421 4.3.2 Shutting down. Try again later."

	// The only two that make a sender give up on a message, because a retry
	// can't deliver it.
	replyTooLarge reply = "552 5.3.4 The message is too large."
	replyEmpty    reply = "554 5.6.0 The message is empty."

	// The name is never the host's. Postfix refuses to deliver to a server
	// that greets it with Postfix's own name, as one on the same host would.
	replyExtended reply = "250-mailarkiv\r\n" +
		"250-PIPELINING\r\n" +
		"250-8BITMIME\r\n" +
		"250-SMTPUTF8\r\n" +
		"250-ENHANCEDSTATUSCODES\r\n" +
		"250 SIZE 150000000"
	replyExtendedPlain reply = "250-mailarkiv\r\n" +
		"250-PIPELINING\r\n" +
		"250-8BITMIME\r\n" +
		"250-SMTPUTF8\r\n" +
		"250-ENHANCEDSTATUSCODES\r\n" +
		"250-STARTTLS\r\n" +
		"250 SIZE 150000000"
)
