//go:build integration

package e2e_test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/dto"
	"room-booking/services/booking/internal/repository/pg"
)

func TestRoomCriteriaAcrossSearchAndSubscriptions(t *testing.T) {
	f := newFixture(t)
	create := func(body string) dto.Room {
		t.Helper()
		var result struct{ Room dto.Room }
		decode(t, f.call("POST", "/rooms/create", f.admin, body), 201, &result)
		schedule := strings.Replace(f.scheduleBody(), f.room, result.Room.ID, 1)
		decode(t, f.call("POST", "/rooms/"+result.Room.ID+"/schedule/create", f.admin, schedule), 201, nil)
		return result.Room
	}
	target := create(`{"name":"Target","capacity":8,"building":"  Север ","equipment":[" Экран ","КАМЕРА","экран"]}`)
	create(`{"name":"Wrong building","capacity":8,"building":"Юг","equipment":["экран","камера"]}`)
	create(`{"name":"One tag","capacity":8,"building":"Север","equipment":["экран"]}`)
	create(`{"name":"Too small","capacity":4,"building":"Север","equipment":["экран","камера"]}`)
	if target.Building == nil || *target.Building != "Север" || !slices.Equal(target.Equipment, []string{"камера", "экран"}) {
		t.Fatalf("created room lost normalized attributes: %+v", target)
	}
	params := url.Values{"building": {"сЕвЕр"}, "equipment": {"экраН", "камера"}, "minCapacity": {"6"}}
	var rooms struct{ Rooms []dto.Room }
	decode(t, f.call("GET", "/rooms/list?"+params.Encode(), f.user, ""), 200, &rooms)
	if len(rooms.Rooms) != 1 || rooms.Rooms[0].ID != target.ID {
		t.Fatalf("filtered rooms: %+v", rooms)
	}
	// The unfiltered catalog includes rooms with unknown attributes as well.
	decode(t, f.call("GET", "/rooms/list", f.user, ""), 200, &rooms)
	if len(rooms.Rooms) != 5 {
		t.Fatalf("unfiltered rooms: %+v", rooms)
	}
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 20).Add(9 * time.Hour)
	params.Set("start", start.Format(time.RFC3339))
	type match struct {
		Room dto.Room
		Slot slot
	}
	matches := func(path string) []match {
		t.Helper()
		var result struct{ Matches []match }
		decode(t, f.call("GET", path, f.user, ""), 200, &result)
		return result.Matches
	}
	exact := matches("/rooms/search?" + params.Encode())
	if len(exact) != 1 || exact[0].Room.ID != target.ID {
		t.Fatalf("exact search: %+v", exact)
	}
	params.Set("end", start.Add(time.Hour).Format(time.RFC3339))
	nearby := matches("/rooms/alternatives?" + params.Encode())
	if len(nearby) != 2 || nearby[0].Room.ID != target.ID || nearby[1].Room.ID != target.ID {
		t.Fatalf("alternatives: %+v", nearby)
	}
	book := func(slotID string) booking {
		t.Helper()
		return readBooking(t, f.call("POST", "/bookings/create", f.user, fmt.Sprintf(`{"slotId":%q}`, slotID)), 201)
	}
	first, second := book(nearby[0].Slot.ID), book(nearby[1].Slot.ID)
	reschedule := f.call("POST", "/bookings/"+second.ID+"/reschedule?"+params.Encode(), f.user,
		fmt.Sprintf(`{"fromSlotId":%q,"slotId":%q}`, nearby[1].Slot.ID, nearby[0].Slot.ID))
	checkError(t, reschedule, 409, "SLOT_ALREADY_BOOKED")
	link, ok := strings.CutSuffix(reschedule.header.Get("Link"), `>; rel="alternate"`)
	if !ok || !strings.HasPrefix(link, "</rooms/alternatives?") || len(matches(link[1:])) != 0 {
		t.Fatalf("alternatives link lost criteria: %q", link)
	}

	subscribe := func(building, equipment string) domain.Subscription {
		t.Helper()
		payload := fmt.Sprintf(`{"start":%q,"minCapacity":6,"building":%q,"equipment":%s}`, start.Format(time.RFC3339), building, equipment)
		var out struct{ Subscription domain.Subscription }
		decode(t, f.call("POST", "/subscriptions", f.user, payload), 201, &out)
		return out.Subscription
	}
	pending := subscribe("Север", `["камера","экран"]`)
	replay := subscribe("  СЕВЕР ", `["Экран","камера","экран"]`)
	if pending.ID != replay.ID || pending.NotifiedAt != nil || pending.Building == nil || *pending.Building != "север" ||
		!slices.Equal(pending.Equipment, []string{"камера", "экран"}) {
		t.Fatalf("pending %+v replay %+v", pending, replay)
	}
	otherBuilding := subscribe("Юг", `["камера","экран"]`)
	otherEquipment := subscribe("Север", `["экран"]`)
	if otherBuilding.ID == pending.ID || otherEquipment.ID == pending.ID || otherBuilding.ID == otherEquipment.ID ||
		otherBuilding.NotifiedAt == nil || otherEquipment.NotifiedAt == nil {
		t.Fatalf("subscriptions with distinct criteria: %+v %+v", otherBuilding, otherEquipment)
	}
	decode(t, f.call("POST", "/bookings/"+first.ID+"/cancel", f.user, ""), 200, nil)
	store := pg.New(f.pool)
	if err := store.NotifyReleasedSlots(t.Context(), []string{nearby[0].Slot.ID}); err != nil {
		t.Fatal(err)
	}
	var notices struct{ Notifications []domain.AvailabilityNotice }
	decode(t, f.call("GET", "/notifications", f.user, ""), 200, &notices)
	if len(notices.Notifications) != 3 {
		t.Fatalf("notifications: %+v", notices)
	}
	bySubscription := make(map[string]domain.AvailabilityNotice)
	for _, n := range notices.Notifications {
		bySubscription[n.SubscriptionID] = n
	}
	if bySubscription[pending.ID].SlotID != nearby[0].Slot.ID || bySubscription[otherBuilding.ID].RoomID == target.ID ||
		bySubscription[otherEquipment.ID].RoomID == target.ID || len(bySubscription) != 3 {
		t.Fatalf("notifications ignored filter: %+v", notices)
	}
	for _, query := range []string{"building=A&building=B", "equipment=", "building=%00", "equipment=%ff"} {
		checkError(t, f.call("GET", "/rooms/list?"+query, f.user, ""), 400, "INVALID_REQUEST")
	}
}
