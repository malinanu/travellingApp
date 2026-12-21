// Fixed app options: the time-of-day slots and vibe tags the app offers,
// plus the bundled travel styles that SignupOptions.bundled falls back to
// before GET /signup-options answers (admins manage the live list).
// Places, travellers, groups and trips all come from the API.

import '../models/models.dart';

const travelStyles = [
  TravelStyle(id: 'nomad', label: 'Digital Nomad', icon: 'Laptop', blurb: 'Fast Wi-Fi, good coffee, places to focus.'),
  TravelStyle(id: 'surf', label: 'Surf Traveler', icon: 'Waves', blurb: 'Breaks, board rentals, dawn patrol.'),
  TravelStyle(id: 'luxury', label: 'Luxury', icon: 'Gem', blurb: 'Refined stays, fine dining, sunset views.'),
  TravelStyle(id: 'backpacker', label: 'Backpacker', icon: 'Backpack', blurb: 'Cheap eats, hostels, good company.'),
];

const timeSlots = [
  TimeSlot(id: 'morning', label: 'Morning', icon: 'Sunrise', range: '6–11 AM'),
  TimeSlot(id: 'afternoon', label: 'Afternoon', icon: 'Sun', range: '11–4 PM'),
  TimeSlot(id: 'evening', label: 'Evening', icon: 'Sunset', range: '4–10 PM'),
];

const vibes = [
  VibeTag(id: 'productive', label: 'Productive', icon: 'Laptop', color: 0xFF0B6F86),
  VibeTag(id: 'loud', label: 'Loud', icon: 'Volume2', color: 0xFFF0682F),
  VibeTag(id: 'crowded', label: 'Crowded', icon: 'Users', color: 0xFF6C8582),
];
