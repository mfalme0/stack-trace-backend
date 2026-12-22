package messaging

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	db     *platform.DB
	redis  *platform.RedisClient
	outbox *outbox.Outbox
}

func NewService(db *platform.DB, redis *platform.RedisClient, outbox *outbox.Outbox) *Service {
	return &Service{
		db:     db,
		redis:  redis,
		outbox: outbox,
	}
}

type Conversation struct {
	ID          uuid.UUID
	MatchID     uuid.UUID
	CreatedAt   time.Time
	Status      string
	OtherUser   *ConversationUser
	LastMessage *Message
	UnreadCount int
}

type ConversationUser struct {
	ID          uuid.UUID
	DisplayName string
	AvatarURL   *string
}

type Message struct {
	ID               uuid.UUID
	ConversationID   uuid.UUID
	SenderUserID     uuid.UUID
	ClientMessageID  string
	Body             *string
	MessageType      string
	ModerationStatus string
	CreatedAt        time.Time
	EditedAt         *time.Time
	DeletedAt        *time.Time
	Sender           *MessageSender
	Attachments      []Attachment
}

type MessageSender struct {
	ID          uuid.UUID
	DisplayName string
}

type Attachment struct {
	ID                uuid.UUID
	ObjectKey         string
	MediaType         string
	ModerationStatus  string
}

type Cursor struct {
	LastSeenAt    time.Time
	LastMessageID uuid.UUID
}

// GetConversations returns all conversations for a user with pagination
func (s *Service) GetConversations(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]Conversation, *Cursor, bool, error) {
	// Build query with cursor support
	// Unread count: messages after the user's last_read_message_id
	baseQuery := `
		SELECT c.id, c.match_id, c.created_at, c.status,
		       p.id, p.display_name, p.avatar_url,
		       lm.id, lm.conversation_id, lm.sender_user_id, lm.client_message_id, lm.body, lm.message_type, lm.moderation_status, lm.created_at,
		       COALESCE((
		           SELECT COUNT(*)
		           FROM messages m2
		           WHERE m2.conversation_id = c.id
		             AND m2.moderation_status = 'approved'
		             AND (
		                 cm.last_read_message_id IS NULL
		                 OR m2.created_at > (
		                     SELECT created_at FROM messages WHERE id = cm.last_read_message_id
		                 )
		             )
		       ), 0) as unread_count
		FROM conversations c
		JOIN conversation_members cm ON cm.conversation_id = c.id
		JOIN matches m ON m.id = c.match_id
		JOIN profiles p ON p.user_id = CASE WHEN m.user_a_id = $1 THEN m.user_b_id ELSE m.user_a_id END
		LEFT JOIN LATERAL (
			SELECT id, conversation_id, sender_user_id, client_message_id, body, message_type, moderation_status, created_at
			FROM messages
			WHERE conversation_id = c.id
			  AND moderation_status = 'approved'
			ORDER BY created_at DESC
			LIMIT 1
		) lm ON true
		WHERE cm.user_id = $1 AND c.status = 'active'
	`

	args := []interface{}{userID}
	paramIdx := 2

	if cursor != nil {
		baseQuery += fmt.Sprintf(` AND COALESCE(lm.created_at, c.created_at) < $%d`, paramIdx)
		args = append(args, cursor.LastSeenAt)
		paramIdx++
	}

	baseQuery += fmt.Sprintf(` ORDER BY COALESCE(lm.created_at, c.created_at) DESC LIMIT $%d`, paramIdx)
	args = append(args, limit+1)

	rows, err := s.db.Pool.Query(ctx, baseQuery, args...)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var conversations []Conversation
	var lastCursor *Cursor

	for rows.Next() {
		var conv Conversation
		var otherUser ConversationUser
		var lastMessage *Message
		var msgBody, msgType, msgModStatus *string
		var msgCreatedAt *time.Time
		var msgID, msgConvID, msgSenderID *uuid.UUID
		var msgClientMsgID *string

		err := rows.Scan(
			&conv.ID, &conv.MatchID, &conv.CreatedAt, &conv.Status,
			&otherUser.ID, &otherUser.DisplayName, &otherUser.AvatarURL,
			&msgID, &msgConvID, &msgSenderID, &msgClientMsgID,
			&msgBody, &msgType, &msgModStatus, &msgCreatedAt,
			&conv.UnreadCount,
		)
		if err != nil {
			return nil, nil, false, err
		}

		conv.OtherUser = &otherUser

		if msgBody != nil && msgID != nil {
			lastMessage = &Message{
				ID:              *msgID,
				ConversationID:  *msgConvID,
				SenderUserID:    *msgSenderID,
				ClientMessageID: *msgClientMsgID,
				Body:            msgBody,
				MessageType:     *msgType,
				ModerationStatus: *msgModStatus,
				CreatedAt:       *msgCreatedAt,
			}
			conv.LastMessage = lastMessage
		}

		conversations = append(conversations, conv)
	}

	hasMore := len(conversations) > limit
	if hasMore {
		conversations = conversations[:limit]
		last := conversations[len(conversations)-1]
		if last.LastMessage != nil {
			lastCursor = &Cursor{
				LastSeenAt:    last.LastMessage.CreatedAt,
				LastMessageID: last.LastMessage.ID,
			}
		}
	}

	return conversations, lastCursor, hasMore, nil
}

// GetMessages returns messages for a conversation with cursor pagination (before cursor)
func (s *Service) GetMessages(ctx context.Context, userID, conversationID uuid.UUID, cursor *Cursor, limit int) ([]Message, *Cursor, bool, error) {
	// Verify user is member of conversation
	member, err := s.isConversationMember(ctx, userID, conversationID)
	if err != nil {
		return nil, nil, false, err
	}
	if !member {
		return nil, nil, false, platform.ErrForbidden
	}

	// Build query with cursor support
	query := `
		SELECT m.id, m.conversation_id, m.sender_user_id, m.client_message_id, m.body, m.message_type, m.moderation_status, m.created_at, m.edited_at, m.deleted_at,
		       p.id, p.display_name,
		       a.id, a.object_key, a.media_type, a.moderation_status
		FROM messages m
		JOIN profiles p ON p.user_id = m.sender_user_id
		LEFT JOIN message_attachments a ON a.message_id = m.id AND a.moderation_status = 'approved'
		WHERE m.conversation_id = $1
		  AND m.moderation_status = 'approved'
	`

	args := []interface{}{conversationID}
	paramIdx := 2

	if cursor != nil {
		query += fmt.Sprintf(` AND m.created_at < $%d`, paramIdx)
		args = append(args, cursor.LastSeenAt)
		paramIdx++
	}

	query += fmt.Sprintf(` ORDER BY m.created_at DESC LIMIT $%d`, paramIdx)
	args = append(args, limit+1)

	rows, err := s.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var messages []Message
	var lastCursor *Cursor
	attachmentsMap := make(map[uuid.UUID][]Attachment)

	for rows.Next() {
		var msg Message
		var sender MessageSender
		var attachmentID *uuid.UUID
		var attachmentObjectKey, attachmentMediaType, attachmentModStatus *string

		err := rows.Scan(
			&msg.ID, &msg.ConversationID, &msg.SenderUserID, &msg.ClientMessageID, &msg.Body, &msg.MessageType, &msg.ModerationStatus, &msg.CreatedAt, &msg.EditedAt, &msg.DeletedAt,
			&sender.ID, &sender.DisplayName,
			&attachmentID, &attachmentObjectKey, &attachmentMediaType, &attachmentModStatus,
		)
		if err != nil {
			return nil, nil, false, err
		}

		msg.Sender = &sender

		if attachmentID != nil {
			attachmentsMap[msg.ID] = append(attachmentsMap[msg.ID], Attachment{
				ID:                *attachmentID,
				ObjectKey:         *attachmentObjectKey,
				MediaType:         *attachmentMediaType,
				ModerationStatus:  *attachmentModStatus,
			})
		}

		messages = append(messages, msg)
	}

	// Attach attachments to messages
	for i := range messages {
		if atts, ok := attachmentsMap[messages[i].ID]; ok {
			messages[i].Attachments = atts
		}
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
		last := messages[len(messages)-1]
		lastCursor = &Cursor{
			LastSeenAt:    last.CreatedAt,
			LastMessageID: last.ID,
		}
	}

	return messages, lastCursor, hasMore, nil
}

// SendMessage sends a message with idempotency (client_message_id) and block enforcement
func (s *Service) SendMessage(ctx context.Context, userID, conversationID uuid.UUID, body *string, messageType string, clientMessageID string, attachmentIDs []uuid.UUID) (*Message, error) {
	// Verify user is member of conversation
	member, err := s.isConversationMember(ctx, userID, conversationID)
	if err != nil {
		return nil, err
	}
	if !member {
		return nil, platform.ErrForbidden
	}

	// Check for duplicate client message ID (idempotency)
	existing, err := s.getMessageByClientID(ctx, userID, clientMessageID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil // Idempotent - return existing message
	}

	// Verify other participant - check blocks in both directions
	otherUserID, err := s.getOtherParticipant(ctx, userID, conversationID)
	if err != nil {
		return nil, err
	}

	// Check if other user blocked the sender
	blocked, err := s.isBlocked(ctx, otherUserID, userID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, platform.ErrBlocked
	}

	// Check if sender blocked the other user
	blocked, err = s.isBlocked(ctx, userID, otherUserID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, platform.ErrBlocked
	}

	// Create message in transaction - persist before ack
	var msg *Message
	err = s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		query := `
			INSERT INTO messages (conversation_id, sender_user_id, client_message_id, body, message_type)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at
		`
		msg = &Message{
			ConversationID:   conversationID,
			SenderUserID:     userID,
			ClientMessageID:  clientMessageID,
			Body:             body,
			MessageType:      messageType,
			ModerationStatus: "pending",
		}

		err := tx.QueryRow(ctx, query, conversationID, userID, clientMessageID, body, messageType).Scan(&msg.ID, &msg.CreatedAt)
		if err != nil {
			return err
		}

		// Attach attachments if any
		for _, attID := range attachmentIDs {
			query := `
				UPDATE message_attachments SET message_id = $1 WHERE id = $2
			`
			_, err := tx.Exec(ctx, query, msg.ID, attID)
			if err != nil {
				return err
			}
		}

		// Publish outbox event for async processing (notifications, etc.)
		payload := map[string]interface{}{
			"message_id":       msg.ID,
			"conversation_id":  conversationID,
			"sender_user_id":   userID,
			"message_type":     messageType,
		}

		if err := s.outbox.AddEvent(ctx, tx, "message", msg.ID, platform.OutboxEventMessageCreated, payload); err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	// Get sender info
	sender, _ := s.getUserProfile(ctx, userID)
	msg.Sender = &MessageSender{
		ID:          userID,
		DisplayName: sender.DisplayName,
	}

	return msg, nil
}

// MarkAsRead marks messages as read by updating last_read_message_id
func (s *Service) MarkAsRead(ctx context.Context, userID, conversationID uuid.UUID) error {
	// Verify user is member
	member, err := s.isConversationMember(ctx, userID, conversationID)
	if err != nil {
		return err
	}
	if !member {
		return platform.ErrForbidden
	}

	// Get latest approved message ID
	query := `
		SELECT id FROM messages WHERE conversation_id = $1 AND moderation_status = 'approved' ORDER BY created_at DESC LIMIT 1
	`
	var lastMessageID *uuid.UUID
	err = s.db.Pool.QueryRow(ctx, query, conversationID).Scan(&lastMessageID)
	if err != nil {
		return nil // No messages yet
	}

	if lastMessageID != nil {
		query := `
			UPDATE conversation_members SET last_read_message_id = $1 WHERE conversation_id = $2 AND user_id = $3
		`
		_, err = s.db.Pool.Exec(ctx, query, *lastMessageID, conversationID, userID)
	}

	return err
}

// Private methods

func (s *Service) isConversationMember(ctx context.Context, userID, conversationID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id = $1 AND user_id = $2)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, conversationID, userID).Scan(&exists)
	return exists, err
}

func (s *Service) getOtherParticipant(ctx context.Context, userID, conversationID uuid.UUID) (uuid.UUID, error) {
	query := `
		SELECT CASE WHEN m.user_a_id = $1 THEN m.user_b_id ELSE m.user_a_id END
		FROM conversations c
		JOIN matches m ON m.id = c.match_id
		WHERE c.id = $2
	`
	var otherID uuid.UUID
	err := s.db.Pool.QueryRow(ctx, query, userID, conversationID).Scan(&otherID)
	return otherID, err
}

func (s *Service) isBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM blocks WHERE blocker_user_id = $1 AND blocked_user_id = $2)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, blockerID, blockedID).Scan(&exists)
	return exists, err
}

func (s *Service) getMessageByClientID(ctx context.Context, userID uuid.UUID, clientMessageID string) (*Message, error) {
	query := `
		SELECT m.id, m.conversation_id, m.sender_user_id, m.client_message_id, m.body, m.message_type, m.moderation_status, m.created_at
		FROM messages m
		WHERE m.sender_user_id = $1 AND m.client_message_id = $2
	`
	var msg Message
	err := s.db.Pool.QueryRow(ctx, query, userID, clientMessageID).Scan(
		&msg.ID, &msg.ConversationID, &msg.SenderUserID, &msg.ClientMessageID, &msg.Body, &msg.MessageType, &msg.ModerationStatus, &msg.CreatedAt,
	)
	if err != nil {
		return nil, nil
	}
	return &msg, nil
}

func (s *Service) getUserProfile(ctx context.Context, userID uuid.UUID) (*UserProfile, error) {
	query := `SELECT id, user_id, display_name FROM profiles WHERE user_id = $1`
	var profile UserProfile
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&profile.ID, &profile.UserID, &profile.DisplayName)
	if err != nil {
		return nil, err
	}
	return &profile, nil
}

type UserProfile struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	DisplayName string
}