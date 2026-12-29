package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/spotto/server/internal/auth"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// Only the mobile app uses this socket, and it sends no Origin header.
	// Rejecting every browser origin shuts out cross-site WebSocket
	// hijacking, on top of the bearer token the route already requires.
	CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == ""
	},
}

// LocationUpdate represents a single live location broadcast.
type LocationUpdate struct {
	UserID string  `json:"userId"`
	Lat    float64 `json:"lat"`
	Lng    float64 `json:"lng"`
}

func validLatLng(lat, lng float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lng) &&
		lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180
}

// handleGroupWS streams live locations between members of one group. It
// sits behind Authenticated: the sender's identity comes from the token,
// never from the URL, and only the group's owner or members can join.
// Otherwise anyone holding a group code could watch members' positions.
//
// Each socket has one writer goroutine, a read size limit, ping/pong with a
// read deadline (so dead phones are dropped), a per-socket message rate
// limit, and a periodic membership re-check.
func (s *Server) handleGroupWS(w http.ResponseWriter, r *http.Request) {
	userID := auth.FromContext(r.Context()).Subject
	groupID := r.URL.Query().Get("groupId")
	if groupID == "" {
		writeErr(w, http.StatusBadRequest, "Choose a group to join.")
		return
	}
	ok, err := s.Store.IsGroupParticipant(r.Context(), groupID, userID)
	if err != nil {
		writeInternalErr(w, err, "group ws: check membership group="+groupID+" user="+userID)
		return
	}
	if !ok {
		writeErr(w, http.StatusForbidden, "You're not in this group. Ask its owner for the group code to join.")
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade has already answered the client with an HTTP error.
		log.Printf("group ws: websocket upgrade failed (group_id=%s user_id=%s): %v", groupID, userID, err)
		return
	}

	client := newGroupClient(conn, userID)
	s.GroupHub.register(groupID, client)
	defer s.GroupHub.unregister(groupID, client)
	go client.writePump()

	conn.SetReadLimit(wsMaxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})

	limiter := newTokenBucket(wsMsgsPerSecond, wsMsgBurst, time.Now())
	nextMembershipCheck := time.Now().Add(wsMembershipRecheck)

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
				log.Printf("group ws: socket closed unexpectedly (group_id=%s user_id=%s): %v", groupID, userID, err)
			}
			return
		}
		now := time.Now()
		_ = conn.SetReadDeadline(now.Add(wsPongWait))

		if now.After(nextMembershipCheck) {
			nextMembershipCheck = now.Add(wsMembershipRecheck)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			still, err := s.Store.IsGroupParticipant(ctx, groupID, userID)
			cancel()
			if err != nil {
				// Keep the socket; the next check tries again.
				log.Printf("group ws: membership re-check failed (group_id=%s user_id=%s): %v", groupID, userID, err)
			} else if !still {
				return
			}
		}

		if !limiter.allow(now) {
			continue
		}

		var update LocationUpdate
		if err := json.Unmarshal(message, &update); err != nil || !validLatLng(update.Lat, update.Lng) {
			continue
		}
		// The sender is always the token's user, whatever the client sent.
		update.UserID = userID
		broadcastMsg, err := json.Marshal(update)
		if err != nil {
			continue
		}
		s.GroupHub.broadcast(groupID, client, broadcastMsg)
	}
}
