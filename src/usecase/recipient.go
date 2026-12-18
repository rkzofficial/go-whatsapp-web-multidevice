package usecase

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/pagination"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
)

func contactTarget(req chat.SaveContactRequest) (types.JID, error) {
	number := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(req.Phone), "+"), "@s.whatsapp.net")
	if !req.AccountWide || number == "" || len(number) > 15 || number[0] == '0' || strings.Trim(number, "0123456789") != "" || strings.TrimSpace(req.Name) == "" || strings.IndexFunc(req.Name+req.FirstName, unicode.IsControl) >= 0 {
		return types.EmptyJID, errors.New("provide an international number, valid contact name and account_wide=true")
	}
	return types.NewJID(number, types.DefaultUserServer), nil
}
func contactPatch(req chat.SaveContactRequest, target, lid types.JID) (appstate.PatchInfo, error) {
	if lid.User == "" || lid.Server != types.HiddenUserServer {
		return appstate.PatchInfo{}, errors.New("no verified WhatsApp LID for this number")
	}
	name, first := strings.TrimSpace(req.Name), strings.TrimSpace(req.FirstName)
	if first == "" {
		first = strings.Fields(name)[0]
	}
	pn, hidden := target.String(), lid.ToNonAD().String()
	action := &waSyncAction.ContactAction{FullName: &name, FirstName: &first, PnJID: &pn, LidJID: &hidden, SaveOnPrimaryAddressbook: &req.Phonebook}
	mutation := appstate.MutationInfo{Index: []string{appstate.IndexContact, pn}, Version: 2, Value: &waSyncAction.SyncActionValue{ContactAction: action}}
	return appstate.PatchInfo{Type: appstate.WAPatchCriticalUnblockLow, Mutations: []appstate.MutationInfo{mutation}}, nil
}
func (s serviceChat) SaveContact(ctx context.Context, req chat.SaveContactRequest) (string, error) {
	target, err := contactTarget(req)
	if err != nil {
		return "", err
	}
	client := whatsapp.ClientFromContext(ctx)
	if client == nil || !client.IsLoggedIn() {
		return "", errors.New("paired account required")
	}
	users, err := client.GetUserInfo(ctx, []types.JID{target})
	if err != nil {
		return "", err
	}
	patch, err := contactPatch(req, target, users[target].LID)
	if err != nil {
		return "", err
	}
	if err = client.SendAppState(ctx, patch); err != nil {
		return "", err
	}
	return target.String(), nil
}

func (s serviceChat) ResolveRecipient(ctx context.Context, query string, limit, offset int) (pagination.Page[chat.Recipient], error) {
	var empty pagination.Page[chat.Recipient]
	query = strings.ToLower(strings.TrimSpace(query))
	device := storageDeviceID(ctx)
	if query == "" || device == "" || limit < 1 || validations.ValidatePage(&limit, offset) != nil {
		return empty, errors.New("provide a search string and valid page")
	}
	labels, err := s.chatStorageRepo.ContactLabels(device, "")
	if err != nil {
		return empty, err
	}
	chats, err := s.chatStorageRepo.GetChats(&storage.ChatFilter{DeviceID: device})
	if err != nil {
		return empty, err
	}
	digits := strings.TrimPrefix(query, "+")
	numeric := digits != "" && strings.Trim(digits, "0123456789") == ""
	matches := map[string]chat.Recipient{}
	add := func(jid, name string) {
		// Group IDs and LIDs can contain a phone number by coincidence.
		if numeric && !strings.HasSuffix(jid, "@"+types.DefaultUserServer) {
			return
		}
		if !historyJID.MatchString(jid) {
			return
		}
		value := strings.ToLower(name)
		if !strings.Contains(value, query) {
			return
		}
		candidate := chat.Recipient{JID: jid, Name: name, Matched: name, Exact: value == query}
		old, exists := matches[jid]
		if !exists || candidate.Exact && !old.Exact {
			matches[jid] = candidate
		}
	}
	for _, l := range labels {
		add(l.JID, l.Value)
	}
	names := map[string]string{}
	for _, c := range chats {
		names[c.JID] = c.Name
		add(c.JID, c.Name)
	}
	client := whatsapp.ClientFromContext(ctx)
	if client != nil && client.Store != nil && client.Store.Contacts != nil {
		contacts, err := client.Store.Contacts.GetAllContacts(ctx)
		if err != nil {
			return empty, err
		}
		for jid, info := range contacts {
			key := jid.ToNonAD().String()
			for _, name := range []string{info.FullName, info.FirstName, info.PushName, info.BusinessName} {
				add(key, name)
			}
			if info.FullName != "" || names[key] == "" {
				names[key] = info.FullName
			}
		}
	}
	for _, l := range labels {
		if l.Kind == "alias" {
			names[l.JID] = l.Value
		} else if names[l.JID] == "" {
			names[l.JID] = l.JID
		}
	}
	for jid := range names {
		add(jid, jid)
		add(jid, strings.SplitN(jid, "@", 2)[0])
		add(jid, "+"+strings.SplitN(jid, "@", 2)[0])
	}
	out := make([]chat.Recipient, 0, len(matches))
	for jid, v := range matches {
		if names[jid] != "" {
			v.Name = names[jid]
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Exact != out[j].Exact {
			return out[i].Exact
		}
		return out[i].JID < out[j].JID
	})
	return pagination.Slice(out, limit, offset), nil
}
