package geolite

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"go4.org/netipx"
)

type IpInfo struct {
	Ip         netip.Addr
	Asn        uint32
	Subnet     netip.Prefix
	Org        string
	CountryIso string
}

type Data struct {
	cidrAs       []cidr2As
	cidrCountry  []cidr2CountryIso
	asIndex      prefixIndex
	countryIndex prefixIndex
	byAsn        map[uint32][]int32
	byCountry    map[string][]int32
}

type (
	cidr2CountryIso struct {
		cidr       netip.Prefix
		countryIso string
	}
	cidr2As struct {
		cidr     netip.Prefix
		asn      uint32
		org      string
		orgLower string
	}
	ipv4Entry struct {
		net   uint32
		index int32
	}
	ipv6Entry struct {
		cidr  netip.Prefix
		index int32
	}
	prefixIndex struct {
		buckets [33][]ipv4Entry
		v6      []ipv6Entry
	}
)

func (l *Data) CountryCidrs(codes []string) *netipx.IPSet {
	var b netipx.IPSetBuilder
	for _, code := range codes {
		for _, idx := range l.byCountry[strings.ToUpper(code)] {
			b.AddPrefix(l.cidrCountry[idx].cidr)
		}
	}
	s, _ := b.IPSet()
	return s
}

func (l *Data) AsnCidrs(asns []uint32, ips []netip.Addr) *netipx.IPSet {
	var b netipx.IPSetBuilder
	add := func(list []uint32) {
		for _, asn := range list {
			for _, idx := range l.byAsn[asn] {
				b.AddPrefix(l.cidrAs[idx].cidr)
			}
		}
	}
	add(asns)
	add(l.Asns(ips))
	s, _ := b.IPSet()
	return s
}

func (l *Data) OrgCidrs(terms []string, asns []uint32, ips []netip.Addr) *netipx.IPSet {
	var needles []string
	appendTerms := func(raw []string) {
		for _, v := range raw {
			if term := strings.TrimSpace(v); term != "" {
				needles = append(needles, strings.ToLower(term))
			}
		}
	}
	appendTerms(terms)
	appendTerms(l.OrgTerms(ips, asns))

	var b netipx.IPSetBuilder
	if len(needles) > 0 {
		for i := range l.cidrAs {
			org := l.cidrAs[i].orgLower
			if slices.ContainsFunc(needles, func(term string) bool { return strings.Contains(org, term) }) {
				b.AddPrefix(l.cidrAs[i].cidr)
			}
		}
	}
	s, _ := b.IPSet()
	return s
}

func (l *Data) Asns(ips []netip.Addr) []uint32 {
	if len(ips) == 0 {
		return []uint32{}
	}
	return uniqueValues(l.matchedAsRows(ips, nil), func(idx int32) (uint32, bool) {
		return l.cidrAs[idx].asn, true
	})
}

func (l *Data) OrgTerms(ips []netip.Addr, asns []uint32) []string {
	if len(ips) == 0 && len(asns) == 0 {
		return nil
	}
	return uniqueValues(l.matchedAsRows(ips, asns), func(idx int32) (string, bool) {
		org := l.cidrAs[idx].org
		return org, strings.TrimSpace(org) != ""
	})
}

func (l *Data) IpInfo(ip netip.Addr) IpInfo {
	info := IpInfo{Ip: ip}
	if idx, ok := l.asIndex.mostSpecific(ip); ok {
		row := l.cidrAs[idx]
		info.Subnet, info.Asn, info.Org = row.cidr, row.asn, row.org
	}
	if idx, ok := l.countryIndex.mostSpecific(ip); ok {
		info.CountryIso = l.cidrCountry[idx].countryIso
	}
	return info
}

func (l *Data) matchedAsRows(ips []netip.Addr, asns []uint32) []int32 {
	var matched []int32
	for _, ip := range ips {
		matched = l.asIndex.matchAll(ip, matched)
	}
	for _, asn := range asns {
		matched = append(matched, l.byAsn[asn]...)
	}
	slices.Sort(matched)
	return matched
}

func (idx *prefixIndex) add(rowIndex int32, cidr netip.Prefix) {
	if cidr.Addr().Is4() {
		raw := cidr.Masked().Addr().As4()
		bits := cidr.Bits()
		idx.buckets[bits] = append(idx.buckets[bits], ipv4Entry{
			net:   binary.BigEndian.Uint32(raw[:]),
			index: rowIndex,
		})
		return
	}
	idx.v6 = append(idx.v6, ipv6Entry{cidr: cidr, index: rowIndex})
}

func (idx *prefixIndex) finalize() {
	for bits := range idx.buckets {
		bucket := idx.buckets[bits]
		if len(bucket) < 2 {
			continue
		}
		slices.SortFunc(bucket, func(a, b ipv4Entry) int {
			return cmp.Or(cmp.Compare(a.net, b.net), cmp.Compare(a.index, b.index))
		})
	}
}

func (idx *prefixIndex) v4Rows(addr uint32, bits int) []ipv4Entry {
	bucket := idx.buckets[bits]
	if len(bucket) == 0 {
		return nil
	}
	target := addr & (^uint32(0) << uint(32-bits))
	pos, found := slices.BinarySearchFunc(bucket, target, func(e ipv4Entry, want uint32) int {
		return cmp.Compare(e.net, want)
	})
	if !found {
		return nil
	}
	end := pos + 1
	for end < len(bucket) && bucket[end].net == target {
		end++
	}
	return bucket[pos:end]
}

func (idx *prefixIndex) mostSpecific(ip netip.Addr) (int32, bool) {
	if addr, v4, ok := unmapV4(ip); ok {
		for bits := 32; bits >= 0; bits-- {
			if rows := idx.v4Rows(v4, bits); len(rows) > 0 {
				return rows[0].index, true
			}
		}
		return 0, false
	} else {
		bestBits := -1
		var best int32
		for _, entry := range idx.v6 {
			if entry.cidr.Bits() > bestBits && entry.cidr.Contains(addr) {
				bestBits = entry.cidr.Bits()
				best = entry.index
			}
		}
		return best, bestBits >= 0
	}
}

func (idx *prefixIndex) matchAll(ip netip.Addr, out []int32) []int32 {
	if addr, v4, ok := unmapV4(ip); ok {
		for bits := 0; bits <= 32; bits++ {
			for _, row := range idx.v4Rows(v4, bits) {
				out = append(out, row.index)
			}
		}
		return out
	} else {
		for _, entry := range idx.v6 {
			if entry.cidr.Contains(addr) {
				out = append(out, entry.index)
			}
		}
		return out
	}
}

func newData(cidrAs []cidr2As, cidrCountry []cidr2CountryIso) *Data {
	l := &Data{
		cidrAs:      cidrAs,
		cidrCountry: cidrCountry,
		byAsn:       make(map[uint32][]int32, len(cidrAs)/4+1),
		byCountry:   make(map[string][]int32, 256),
	}
	for i := range l.cidrAs {
		row := &l.cidrAs[i]
		idx := int32(i)
		l.asIndex.add(idx, row.cidr)
		l.byAsn[row.asn] = append(l.byAsn[row.asn], idx)
	}
	for i, row := range l.cidrCountry {
		idx := int32(i)
		l.countryIndex.add(idx, row.cidr)
		if row.countryIso != "" {
			l.byCountry[row.countryIso] = append(l.byCountry[row.countryIso], idx)
		}
	}
	l.asIndex.finalize()
	l.countryIndex.finalize()
	return l
}

// A non-nil sharedRoot protects the open of an installed set from concurrent publication.
func loadCsv(ctx context.Context, opt config.GeoliteCsvPaths, sharedRoot *string) (*Data, error) {
	paths := [3]string{opt.Asn, opt.Region, opt.Names}
	var files [len(paths)]*os.File
	defer func() {
		for _, file := range files {
			if file != nil {
				file.Close()
			}
		}
	}()

	open := func() error {
		for i, path := range paths {
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			files[i] = file
		}
		return nil
	}
	var err error
	if sharedRoot != nil {
		err = withFiles(ctx, *sharedRoot, open)
	} else {
		err = open()
	}
	if err != nil {
		return nil, err
	}

	gnId2Iso, err := readCountryNames(ctx, files[2])
	if err != nil {
		return nil, err
	}
	cidrAs, err := readAsnCsv(ctx, files[0])
	if err != nil {
		return nil, err
	}
	cidrCountry, err := readCountryCsv(ctx, files[1], gnId2Iso)
	if err != nil {
		return nil, err
	}
	return newData(cidrAs, cidrCountry), nil
}

func readCountryNames(ctx context.Context, f *os.File) (map[int32]string, error) {
	gnId2Iso := make(map[int32]string)
	err := readCsv(ctx, f, 5, func(row []string) error {
		id, err := parseInt32(row[0])
		if err != nil {
			return err
		}
		gnId2Iso[id] = row[4]
		return nil
	})
	return gnId2Iso, err
}

func readAsnCsv(ctx context.Context, f *os.File) ([]cidr2As, error) {
	var cidrAs []cidr2As
	err := readCsv(ctx, f, 3, func(row []string) error {
		cidr, err := netip.ParsePrefix(row[0])
		if err != nil {
			return err
		}
		var asn uint64
		if row[1] != "" {
			if asn, err = strconv.ParseUint(row[1], 10, 32); err != nil {
				return err
			}
		}
		cidrAs = append(cidrAs, cidr2As{cidr: cidr, asn: uint32(asn), org: row[2], orgLower: strings.ToLower(row[2])})
		return nil
	})
	return cidrAs, err
}

func readCountryCsv(ctx context.Context, f *os.File, gnId2Iso map[int32]string) ([]cidr2CountryIso, error) {
	var cidrCountry []cidr2CountryIso
	err := readCsv(ctx, f, 4, func(row []string) error {
		cidr, err := netip.ParsePrefix(row[0])
		if err != nil {
			return err
		}
		var id int32
		for _, value := range row[1:4] {
			if id, err = parseInt32(value); err != nil {
				return err
			}
			if id != 0 {
				break
			}
		}
		cidrCountry = append(cidrCountry, cidr2CountryIso{cidr: cidr, countryIso: gnId2Iso[id]})
		return nil
	})
	return cidrCountry, err
}

func readCsv(ctx context.Context, f *os.File, minFields int, readRow func([]string) error) error {
	path := f.Name()
	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return fmt.Errorf("%s: CSV header: %w", path, err)
	}
	if len(header) < minFields {
		return fmt.Errorf("%s: expected at least %d CSV columns, got %d", path, minFields, len(header))
	}

	rows := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := r.Read()
		if err == io.EOF {
			if rows == 0 {
				return fmt.Errorf("%s: CSV contains no data", path)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rows++
		if err := readRow(row); err != nil {
			line, _ := r.FieldPos(0)
			return fmt.Errorf("%s:%d: %w", path, line, err)
		}
	}
}

func uniqueValues[K comparable](rows []int32, pick func(int32) (K, bool)) []K {
	out := []K{}
	seen := make(map[K]struct{}, len(rows))
	for _, idx := range rows {
		val, ok := pick(idx)
		if !ok {
			continue
		}
		if _, exists := seen[val]; !exists {
			seen[val] = struct{}{}
			out = append(out, val)
		}
	}
	return out
}

func unmapV4(ip netip.Addr) (netip.Addr, uint32, bool) {
	ip = ip.Unmap()
	if !ip.Is4() {
		return ip, 0, false
	}
	raw := ip.As4()
	return ip, binary.BigEndian.Uint32(raw[:]), true
}

func parseInt32(s string) (int32, error) {
	if s == "" {
		return 0, nil
	}
	i, err := strconv.ParseInt(s, 10, 32)
	return int32(i), err
}
