package group

import (
	"context"
)

// IGroupManagement handles basic group management operations
type IGroupManagement interface {
	CommunityGroups(ctx context.Context, parent string) ([]CommunityGroup, error)
	SetCommunityLink(ctx context.Context, parent, child string, link bool) error
	JoinGroupWithLink(ctx context.Context, request JoinGroupWithLinkRequest) (groupID string, err error)
	LeaveGroup(ctx context.Context, request LeaveGroupRequest) (err error)
	CreateGroup(ctx context.Context, request CreateGroupRequest) (groupID string, err error)
	GetGroupInfoFromLink(ctx context.Context, request GetGroupInfoFromLinkRequest) (response GetGroupInfoFromLinkResponse, err error)
	GetGroupInviteLink(ctx context.Context, request GetGroupInviteLinkRequest) (response GetGroupInviteLinkResponse, err error)
	GroupInfo(ctx context.Context, request GroupInfoRequest) (response GroupInfoResponse, err error)
}

// IGroupParticipants handles group participant operations
type IGroupParticipants interface {
	ManageParticipant(ctx context.Context, request ParticipantRequest) (result []ParticipantStatus, err error)
	GetGroupParticipants(ctx context.Context, request GetGroupParticipantsRequest) (response GetGroupParticipantsResponse, err error)
	ExportGroupParticipants(ctx context.Context, groupID string) (GroupParticipantsExport, error)
	GetGroupRequestParticipants(ctx context.Context, request GetGroupRequestParticipantsRequest) (result GroupJoinRequestsResponse, err error)
	ManageGroupRequestParticipants(ctx context.Context, request GroupRequestParticipantsRequest) (result []ParticipantStatus, err error)
}

// IGroupSettings handles group settings operations
type IGroupSettings interface {
	SetGroupPhoto(ctx context.Context, request SetGroupPhotoRequest) (pictureID string, err error)
	SetGroupName(ctx context.Context, request SetGroupNameRequest) (err error)
	SetGroupLocked(ctx context.Context, request SetGroupLockedRequest) (err error)
	SetGroupAnnounce(ctx context.Context, request SetGroupAnnounceRequest) (err error)
	SetGroupMemberAddMode(ctx context.Context, request SetGroupMemberAddModeRequest) error
	SetGroupJoinApproval(ctx context.Context, request SetGroupJoinApprovalRequest) error
	SetGroupTopic(ctx context.Context, request SetGroupTopicRequest) (err error)
}

// IGroupUsecase combines all group interfaces for backward compatibility
type IGroupUsecase interface {
	IGroupManagement
	IGroupParticipants
	IGroupSettings
}

type CommunityGroup struct {
	JID     string `json:"group_id"`
	Name    string `json:"name"`
	Default bool   `json:"is_default"`
}
