// Curated list of major Sri Lankan locations, cities, beaches, and hill-country hubs
// for the Weather Location Picker.

import '../models/models.dart';
import 'sri_lanka_areas.dart';

/// The weather location picker's list: the areas an admin marked "Show in
/// weather picker" (Settings > Areas) once the server's list has loaded,
/// else the bundled [kSriLankaWeatherLocations]. Areas the bundled list
/// already has keep its id, so pinned locations don't duplicate.
List<PinnedLocation> sriLankaWeatherLocations() {
  if (!SriLankaAreas.isRemote) return kSriLankaWeatherLocations;
  return weatherLocationsFor(SriLankaAreas.current);
}

/// [sriLankaWeatherLocations] for a given area list.
List<PinnedLocation> weatherLocationsFor(List<SriLankaArea> areas) {
  final bundledByName = {for (final l in kSriLankaWeatherLocations) l.name.toLowerCase(): l};
  final out = <PinnedLocation>[];
  for (final area in areas) {
    if (!area.showInWeather) continue;
    final known = bundledByName[area.name.toLowerCase()];
    final pin = area.toPinnedLocation();
    out.add(PinnedLocation(id: known?.id ?? pin.id, name: area.name, lat: area.lat, lng: area.lng));
  }
  return out.isEmpty ? kSriLankaWeatherLocations : out;
}

const List<PinnedLocation> kSriLankaWeatherLocations = [
  PinnedLocation(id: 'loc_colombo', name: 'Colombo', lat: 6.9271, lng: 79.8612),
  PinnedLocation(id: 'loc_weligama', name: 'Weligama', lat: 5.9723, lng: 80.4287),
  PinnedLocation(id: 'loc_mirissa', name: 'Mirissa', lat: 5.9483, lng: 80.4552),
  PinnedLocation(id: 'loc_galle', name: 'Galle', lat: 6.0535, lng: 80.2210),
  PinnedLocation(id: 'loc_hikkaduwa', name: 'Hikkaduwa', lat: 6.1394, lng: 80.1063),
  PinnedLocation(id: 'loc_unawatuna', name: 'Unawatuna', lat: 6.0174, lng: 80.2483),
  PinnedLocation(id: 'loc_kandy', name: 'Kandy', lat: 7.2906, lng: 80.6337),
  PinnedLocation(id: 'loc_ella', name: 'Ella', lat: 6.8667, lng: 81.0466),
  PinnedLocation(id: 'loc_nuwara_eliya', name: 'Nuwara Eliya', lat: 6.9497, lng: 80.7891),
  PinnedLocation(id: 'loc_arugambay', name: 'Arugam Bay', lat: 6.8417, lng: 81.8358),
  PinnedLocation(id: 'loc_negombo', name: 'Negombo', lat: 7.2008, lng: 79.8737),
  PinnedLocation(id: 'loc_bentota', name: 'Bentota', lat: 6.4252, lng: 79.9984),
  PinnedLocation(id: 'loc_tangalle', name: 'Tangalle', lat: 6.0242, lng: 80.7937),
  PinnedLocation(id: 'loc_hiriketiya', name: 'Hiriketiya', lat: 5.9647, lng: 80.7061),
  PinnedLocation(id: 'loc_dambulla', name: 'Dambulla', lat: 7.8742, lng: 80.6511),
  PinnedLocation(id: 'loc_sigiriya', name: 'Sigiriya', lat: 7.9570, lng: 80.7603),
  PinnedLocation(id: 'loc_jaffna', name: 'Jaffna', lat: 9.6615, lng: 80.0255),
  PinnedLocation(id: 'loc_trincomalee', name: 'Trincomalee', lat: 8.5874, lng: 81.2152),
  PinnedLocation(id: 'loc_batticaloa', name: 'Batticaloa', lat: 7.7310, lng: 81.6747),
  PinnedLocation(id: 'loc_anuradhapura', name: 'Anuradhapura', lat: 8.3114, lng: 80.4037),
  PinnedLocation(id: 'loc_polonnaruwa', name: 'Polonnaruwa', lat: 7.9403, lng: 81.0188),
  PinnedLocation(id: 'loc_matara', name: 'Matara', lat: 5.9549, lng: 80.5550),
  PinnedLocation(id: 'loc_badulla', name: 'Badulla', lat: 6.9934, lng: 81.0550),
  PinnedLocation(id: 'loc_ratnapura', name: 'Ratnapura', lat: 6.6828, lng: 80.3992),
  PinnedLocation(id: 'loc_pasikuda', name: 'Pasikuda', lat: 7.9272, lng: 81.5645),
  PinnedLocation(id: 'loc_yala', name: 'Yala / Tissamaharama', lat: 6.2828, lng: 81.2872),
  PinnedLocation(id: 'loc_udawalawe', name: 'Udawalawe', lat: 6.4428, lng: 80.8872),
  PinnedLocation(id: 'loc_kalutara', name: 'Kalutara', lat: 6.5854, lng: 79.9607),
  PinnedLocation(id: 'loc_mount_lavinia', name: 'Mount Lavinia', lat: 6.8344, lng: 79.8654),
  PinnedLocation(id: 'loc_chawalakada', name: 'Hikkaduwa North / Dodanduwa', lat: 6.1100, lng: 80.1250),
];
