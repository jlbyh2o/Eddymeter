package decode

import (
	"github.com/netsampler/goflow2/v2/decoders/netflow"
)

// templateKey identifies a template within one exporter.
type templateKey struct {
	version uint16
	domain  uint32
	id      uint16
}

// templateStore holds the NetFlow v9 and IPFIX templates of one exporter,
// keyed by version, observation domain (v9 source ID), and template ID. It
// implements GoFlow2's netflow.NetFlowTemplateSystem. It isn't safe for
// concurrent use: each exporter's packets are decoded by one goroutine.
type templateStore struct {
	templates map[templateKey]any
	limit     int
	// added lists the templates added or refreshed since the last reset, so
	// data sets that arrived before their template can be decoded.
	added []templateKey
	// rejected counts the templates ignored since the last reset because
	// of the limit or an invalid template ID.
	rejected int
}

var _ netflow.NetFlowTemplateSystem = (*templateStore)(nil)

func newTemplateStore(limit int) *templateStore {
	return &templateStore{templates: make(map[templateKey]any), limit: limit}
}

// AddTemplate stores or refreshes a template. A template with no fields is
// an IPFIX template withdrawal (RFC 7011, section 8.1).
//
// Templates beyond the store's limit, or with an ID below 256, are ignored
// and counted rather than returned as errors, because an error would make
// GoFlow2 drop the rest of the packet; data that uses them is reported as a
// template miss instead.
func (s *templateStore) AddTemplate(version uint16, domain uint32, id uint16, template any) error {
	if isWithdrawal(template) {
		s.withdraw(version, domain, id)
		return nil
	}
	key := templateKey{version, domain, id}
	if _, ok := s.templates[key]; id < 256 || (!ok && len(s.templates) >= s.limit) {
		s.rejected++
		return nil
	}
	s.templates[key] = template
	s.added = append(s.added, key)
	return nil
}

// withdraw removes a template. In IPFIX, withdrawing template ID 2 removes
// all of the observation domain's data templates, and ID 3 all of its
// options templates.
func (s *templateStore) withdraw(version uint16, domain uint32, id uint16) {
	if version != uint16(IPFIX) || (id != 2 && id != 3) {
		delete(s.templates, templateKey{version, domain, id})
		return
	}
	for k, t := range s.templates {
		if k.version != version || k.domain != domain {
			continue
		}
		_, options := t.(netflow.IPFIXOptionsTemplateRecord)
		if options == (id == 3) {
			delete(s.templates, k)
		}
	}
}

// GetTemplate returns a template, or netflow.ErrorTemplateNotFound.
func (s *templateStore) GetTemplate(version uint16, domain uint32, id uint16) (any, error) {
	if t, ok := s.templates[templateKey{version, domain, id}]; ok {
		return t, nil
	}
	return nil, netflow.ErrorTemplateNotFound
}

// RemoveTemplate deletes a template and returns it.
func (s *templateStore) RemoveTemplate(version uint16, domain uint32, id uint16) (any, error) {
	key := templateKey{version, domain, id}
	t, ok := s.templates[key]
	if !ok {
		return nil, netflow.ErrorTemplateNotFound
	}
	delete(s.templates, key)
	return t, nil
}

// GetTemplates returns a copy of all templates, keyed the way GoFlow2's own
// template system keys them.
func (s *templateStore) GetTemplates() netflow.FlowBaseTemplateSet {
	out := make(netflow.FlowBaseTemplateSet, len(s.templates))
	for k, t := range s.templates {
		out[uint64(k.version)<<48|uint64(k.domain)<<16|uint64(k.id)] = t
	}
	return out
}

func isWithdrawal(template any) bool {
	switch t := template.(type) {
	case netflow.TemplateRecord:
		return len(t.Fields) == 0
	case netflow.IPFIXOptionsTemplateRecord:
		return len(t.Scopes)+len(t.Options) == 0
	}
	return false
}
